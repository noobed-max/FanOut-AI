"""
demo/app.py — QuillStack local demo: full blog platform + AI + Auth
Data files:
  demo/data/posts.json   — post store (auto-seeded)
  demo/data/users.json   — user store (bcrypt passwords)

Usage:
    bash run.sh
    # or
    source .venv/bin/activate && python3 app.py
"""

import os, time, json, uuid, logging, requests, hashlib, hmac, base64, threading
from datetime import datetime, timedelta, timezone
from functools import wraps
from flask import (Flask, request, jsonify, render_template,
                   abort, redirect, url_for, make_response)
from flask_cors import CORS
from markdown2 import markdown
from slugify import slugify

# ── Logging ───────────────────────────────────────────────────────────────────
logging.basicConfig(level=logging.INFO,
                    format="%(asctime)s [%(levelname)s] %(message)s",
                    datefmt="%H:%M:%S")
log = logging.getLogger("quillstack")

# ── Config ────────────────────────────────────────────────────────────────────
HERMES_URL    = os.getenv("HERMES_URL",    "http://127.0.0.1:8642/v1")
API_KEY       = os.getenv("HERMES_API_KEY","test123")
PORT          = int(os.getenv("PORT", 5000))
POLL_INTERVAL = float(os.getenv("POLL_INTERVAL", 1))   # how often to ask Hermes
# Secret used to sign session tokens — override in production
SESSION_SECRET = os.getenv("SESSION_SECRET", "changeme-super-secret-key-2025")
SESSION_DAYS   = int(os.getenv("SESSION_DAYS", 30))
COOKIE_NAME    = "qs_session"

HEADERS = {"Authorization": f"Bearer {API_KEY}", "Content-Type": "application/json"}

DEFAULT_SYSTEM_PROMPT = """You are QuillStack AI, an expert technical writing assistant.

Your role:
- Draft and improve technical blog posts, documentation, and tutorials
- Explain complex engineering concepts clearly
- Suggest code examples and best practices
- Review writing for clarity, accuracy, and structure

Always respond in clear markdown format. Be concise, practical, and technically accurate.
When writing code examples, always specify the language for syntax highlighting."""

DATA_DIR   = os.path.join(os.path.dirname(__file__), "data")
POSTS_FILE = os.path.join(DATA_DIR, "posts.json")
USERS_FILE = os.path.join(DATA_DIR, "users.json")
os.makedirs(DATA_DIR, exist_ok=True)

# ── Minimal password hashing (no bcrypt dep — uses PBKDF2-SHA256) ─────────────
def _hash_password(password: str) -> str:
    salt = os.urandom(16)
    key  = hashlib.pbkdf2_hmac("sha256", password.encode(), salt, 260_000)
    return base64.b64encode(salt + key).decode()

def _verify_password(password: str, stored: str) -> bool:
    try:
        raw  = base64.b64decode(stored.encode())
        salt = raw[:16]
        key  = raw[16:]
        check = hashlib.pbkdf2_hmac("sha256", password.encode(), salt, 260_000)
        return hmac.compare_digest(key, check)
    except Exception:
        return False

# ── Minimal signed token (no PyJWT dep) ───────────────────────────────────────
def _make_token(user_id: str) -> str:
    """Create a signed token: base64(payload)|signature"""
    exp = int((datetime.now(timezone.utc) + timedelta(days=SESSION_DAYS)).timestamp())
    payload = base64.urlsafe_b64encode(
        json.dumps({"uid": user_id, "exp": exp}).encode()
    ).decode()
    sig = hmac.new(SESSION_SECRET.encode(), payload.encode(), hashlib.sha256).hexdigest()
    return f"{payload}.{sig}"

def _verify_token(token: str) -> str | None:
    """Returns user_id if valid, else None."""
    try:
        payload, sig = token.rsplit(".", 1)
        expected = hmac.new(SESSION_SECRET.encode(), payload.encode(), hashlib.sha256).hexdigest()
        if not hmac.compare_digest(sig, expected):
            return None
        data = json.loads(base64.urlsafe_b64decode(payload + "=="))
        if data["exp"] < time.time():
            return None
        return data["uid"]
    except Exception:
        return None

# ── User store ─────────────────────────────────────────────────────────────────
def load_users() -> dict:
    if not os.path.exists(USERS_FILE):
        return {}
    with open(USERS_FILE) as f:
        return json.load(f)

def save_users(users: dict):
    with open(USERS_FILE, "w") as f:
        json.dump(users, f, indent=2)

# users_db: { user_id: { id, username, email, password_hash, created_at, bio } }
users_db: dict = load_users()

def find_user_by_username(username: str) -> dict | None:
    return next((u for u in users_db.values()
                 if u["username"].lower() == username.lower()), None)

def find_user_by_email(email: str) -> dict | None:
    return next((u for u in users_db.values()
                 if u["email"].lower() == email.lower()), None)

def get_current_user() -> dict | None:
    token = request.cookies.get(COOKIE_NAME, "")
    if not token:
        return None
    uid = _verify_token(token)
    if not uid:
        return None
    return users_db.get(uid)

def login_required(f):
    @wraps(f)
    def decorated(*args, **kwargs):
        user = get_current_user()
        if not user:
            return redirect(url_for("login_page", next=request.path))
        return f(*args, **kwargs)
    return decorated

# ── Seed posts ────────────────────────────────────────────────────────────────
SEED_POSTS = [
    {
        "id": "seed-1", "title": "Building a High-Performance API Gateway with Kong",
        "slug": "building-high-performance-api-gateway-kong",
        "excerpt": "A deep dive into configuring Kong Gateway in DB-less mode for JWT authentication, rate limiting, and zero-downtime deployments.",
        "content": """## Introduction

Kong Gateway is one of the most powerful open-source API gateways available today. When configured in **DB-less mode**, it becomes a stateless, declarative configuration powerhouse — perfect for Kubernetes deployments.

## Why DB-less Mode?

- **No database to manage** — configuration lives in a YAML file
- **GitOps-friendly** — version control your entire gateway config
- **Faster startup** — no database connection on boot

## Setting Up JWT RS256 Authentication

```yaml
consumers:
  - username: platform-jwt-consumer
    jwt_secrets:
      - key: "platform-issuer"
        algorithm: RS256
        rsa_public_key: |
          -----BEGIN PUBLIC KEY-----
          ...your RSA public key here...
          -----END PUBLIC KEY-----
```

> **Important**: The `key` field must match the `iss` claim in your JWT.

## Conclusion

DB-less Kong with declarative configuration is the gold standard for production API gateway deployments.
""",
        "author": "noobed-max", "author_id": "seed-user",
        "hashtags": "kong,kubernetes,api-gateway,jwt",
        "published_at": time.time() - 86400 * 2, "views": 142
    },
    {
        "id": "seed-2", "title": "Vector Embeddings in Production: E5-large-v2 with Milvus",
        "slug": "vector-embeddings-production-e5-milvus",
        "excerpt": "How we use E5-large-v2 on a free Colab GPU to generate semantic embeddings and store them in Milvus for sub-50ms similarity search.",
        "content": """## The Embedding Pipeline

For FanOut-AI, we chose **E5-large-v2** — a 335M parameter model that produces 1024-dimensional vectors.

## Architecture

```
Post Published → Kafka → embedding-client (Go)
  → Valkey Cache (HIT: return cached vector)
  → Colab Flask API (E5-large-v2 on T4 GPU)
  → Milvus (upsert vector)
```

## The TF-IDF Fallback

1. **Valkey cache** — < 1ms, covers ~80% of requests
2. **Colab API** — ~50ms on GPU
3. **TF-IDF hash projection** — always available

This is production-ready, battle-tested semantic search.
""",
        "author": "noobed-max", "author_id": "seed-user",
        "hashtags": "milvus,embeddings,ml,search,golang",
        "published_at": time.time() - 86400, "views": 89
    },
    {
        "id": "seed-3", "title": "Hermes Agent: Building an AI Assistant on top of LLMs",
        "slug": "hermes-agent-ai-assistant-llm",
        "excerpt": "Inside Hermes — the AI agent powering QuillStack's writing assistant. Covers prompt engineering, async run management, and conversation memory.",
        "content": """## What is Hermes?

Hermes is a lightweight AI agent runtime that wraps LLM APIs with:

- **Async run management** — submit a prompt, get a `run_id`, poll for completion
- **Conversation history** — stateful multi-turn sessions
- **REST API** — simple HTTP interface any language can consume

## The REST Interface

```bash
POST /v1/runs
{ "input": "...", "conversation_history": [...] }
→ { "run_id": "run-abc123" }

GET /v1/runs/run-abc123
→ { "status": "completed", "output": "..." }
```

## System Prompt Engineering

Keep it under 500 tokens, be specific about format, and include 2-3 concrete behavioral rules.
""",
        "author": "noobed-max", "author_id": "seed-user",
        "hashtags": "ai,llm,hermes,python,agents",
        "published_at": time.time() - 3600 * 6, "views": 211
    },
]

# ── Post store ────────────────────────────────────────────────────────────────
def load_posts() -> list[dict]:
    if not os.path.exists(POSTS_FILE):
        save_posts(SEED_POSTS)
        return list(SEED_POSTS)
    with open(POSTS_FILE) as f:
        return json.load(f)

def save_posts(posts: list[dict]):
    with open(POSTS_FILE, "w") as f:
        json.dump(posts, f, indent=2)

posts_db: list[dict] = load_posts()

def find_post(slug: str) -> dict | None:
    return next((p for p in posts_db if p["slug"] == slug), None)

# ── AI session store ──────────────────────────────────────────────────────────
ai_sessions: dict[str, list] = {}
state = {"system_prompt": DEFAULT_SYSTEM_PROMPT}

# ── Flask app ─────────────────────────────────────────────────────────────────
app = Flask(__name__, template_folder="templates")
CORS(app)

@app.template_filter("timestamp")
def timestamp_filter(ts: int) -> str:
    try:
        return datetime.fromtimestamp(ts).strftime("%b %d, %Y")
    except Exception:
        return "—"

# ── Auth page routes ──────────────────────────────────────────────────────────

@app.get("/login")
def login_page():
    if get_current_user():
        return redirect("/")
    return render_template("login.html", page="login",
                           next=request.args.get("next", "/"),
                           error=None)

@app.post("/login")
def login_submit():
    username = (request.form.get("username") or "").strip()
    password = request.form.get("password") or ""
    next_url = request.form.get("next", "/")

    user = find_user_by_username(username)
    if not user or not _verify_password(password, user["password_hash"]):
        return render_template("login.html", page="login",
                               next=next_url,
                               error="Invalid username or password")

    token = _make_token(user["id"])
    resp  = make_response(redirect(next_url or "/"))
    resp.set_cookie(COOKIE_NAME, token, max_age=SESSION_DAYS * 86400,
                    httponly=True, samesite="Lax")
    log.info("Login: %s", username)
    return resp

@app.get("/register")
def register_page():
    if get_current_user():
        return redirect("/")
    return render_template("register.html", page="register", error=None)

@app.post("/register")
def register_submit():
    username = (request.form.get("username") or "").strip()
    email    = (request.form.get("email")    or "").strip().lower()
    password = request.form.get("password") or ""
    bio      = (request.form.get("bio")     or "").strip()

    # Validate
    if len(username) < 3:
        return render_template("register.html", page="register",
                               error="Username must be at least 3 characters")
    if len(password) < 6:
        return render_template("register.html", page="register",
                               error="Password must be at least 6 characters")
    if not email or "@" not in email:
        return render_template("register.html", page="register",
                               error="Enter a valid email address")
    if find_user_by_username(username):
        return render_template("register.html", page="register",
                               error="Username already taken")
    if find_user_by_email(email):
        return render_template("register.html", page="register",
                               error="Email already registered")

    uid  = str(uuid.uuid4())
    user = {
        "id":            uid,
        "username":      username,
        "email":         email,
        "password_hash": _hash_password(password),
        "bio":           bio,
        "created_at":    time.time(),
    }
    users_db[uid] = user
    save_users(users_db)
    log.info("Registered: %s (%s)", username, email)

    token = _make_token(uid)
    resp  = make_response(redirect("/"))
    resp.set_cookie(COOKIE_NAME, token, max_age=SESSION_DAYS * 86400,
                    httponly=True, samesite="Lax")
    return resp

@app.get("/logout")
def logout():
    resp = make_response(redirect("/login"))
    resp.delete_cookie(COOKIE_NAME)
    return resp

@app.get("/profile")
@login_required
def profile_page():
    user = get_current_user()
    my_posts = [p for p in posts_db if p.get("author_id") == user["id"]]
    my_posts.sort(key=lambda p: p["published_at"], reverse=True)
    return render_template("profile.html", page="profile",
                           user=user, my_posts=my_posts)

@app.post("/profile/update")
@login_required
def profile_update():
    user = get_current_user()
    bio  = (request.form.get("bio") or "").strip()
    users_db[user["id"]]["bio"] = bio
    save_users(users_db)
    return redirect("/profile")

# ── Page routes ───────────────────────────────────────────────────────────────

@app.get("/")
def feed():
    user = get_current_user()
    sorted_posts = sorted(posts_db, key=lambda p: p["published_at"], reverse=True)
    return render_template("feed.html", posts=sorted_posts, page="feed",
                           current_user=user)

@app.get("/post/<slug>")
def post_view(slug: str):
    post = find_post(slug)
    if not post:
        abort(404)
    post["views"] = post.get("views", 0) + 1
    save_posts(posts_db)
    content_html = markdown(post["content"],
                            extras=["fenced-code-blocks", "tables", "strike", "task_list"])
    user = get_current_user()
    return render_template("post.html", post=post,
                           content_html=content_html, page="post",
                           current_user=user)

@app.get("/write")
@login_required
def write():
    user = get_current_user()
    return render_template("write.html", page="write",
                           system_prompt=state["system_prompt"],
                           current_user=user)

@app.get("/search")
def search_page():
    user = get_current_user()
    return render_template("search.html", page="search", current_user=user)

@app.get("/ai")
@login_required
def ai_page():
    user = get_current_user()
    return render_template("ai.html", page="ai",
                           system_prompt=state["system_prompt"],
                           current_user=user)

# ── API: Auth ─────────────────────────────────────────────────────────────────

@app.get("/api/me")
def api_me():
    user = get_current_user()
    if not user:
        return jsonify({"authenticated": False}), 401
    return jsonify({
        "authenticated": True,
        "id":       user["id"],
        "username": user["username"],
        "bio":      user.get("bio", ""),
        "created_at": user["created_at"],
    })

# ── API: Posts ────────────────────────────────────────────────────────────────

@app.get("/api/posts")
def api_posts():
    cursor = request.args.get("cursor", "")
    limit  = int(request.args.get("limit", 10))
    sorted_p = sorted(posts_db, key=lambda p: p["published_at"], reverse=True)
    start = 0
    if cursor:
        ids = [p["id"] for p in sorted_p]
        start = ids.index(cursor) + 1 if cursor in ids else 0
    page = sorted_p[start:start + limit]
    next_cursor = page[-1]["id"] if len(page) == limit and start + limit < len(sorted_p) else None
    return jsonify({"posts": page, "next_cursor": next_cursor})

@app.post("/api/posts")
def create_post():
    user = get_current_user()
    if not user:
        return jsonify({"error": "Authentication required"}), 401

    body    = request.get_json(silent=True) or {}
    title   = (body.get("title")   or "").strip()
    content = (body.get("content") or "").strip()
    if not title or not content:
        return jsonify({"error": "title and content are required"}), 400

    slug = slugify(title)
    existing = [p["slug"] for p in posts_db]
    if slug in existing:
        slug = slug + "-" + uuid.uuid4().hex[:4]

    post = {
        "id":          str(uuid.uuid4()),
        "title":       title,
        "slug":        slug,
        "excerpt":     body.get("excerpt") or content[:160].strip() + "…",
        "content":     content,
        "author":      user["username"],
        "author_id":   user["id"],
        "hashtags":    body.get("hashtags", ""),
        "published_at": time.time(),
        "views":       0,
    }
    posts_db.insert(0, post)
    save_posts(posts_db)
    log.info("Post created by %s: %s", user["username"], title)
    return jsonify({"post_id": post["id"], "slug": slug})

@app.delete("/api/posts/<post_id>")
def delete_post(post_id: str):
    global posts_db
    user = get_current_user()
    if not user:
        return jsonify({"error": "Authentication required"}), 401
    post = next((p for p in posts_db if p["id"] == post_id), None)
    if post and post.get("author_id") != user["id"]:
        return jsonify({"error": "Not your post"}), 403
    posts_db = [p for p in posts_db if p["id"] != post_id]
    save_posts(posts_db)
    return jsonify({"ok": True})

@app.get("/api/search")
def api_search():
    q   = (request.args.get("q")       or "").lower().strip()
    tag = (request.args.get("hashtag") or "").lower().strip()
    if not q and not tag:
        return jsonify({"results": []})
    results = []
    for p in posts_db:
        score = 0
        if q:
            if q in p["title"].lower():             score += 3
            if q in p.get("excerpt", "").lower():   score += 2
            if q in p.get("content", "").lower():   score += 1
            if q in p.get("hashtags", "").lower():  score += 2
        if tag:
            if tag in p.get("hashtags", "").lower(): score += 5
        if score > 0:
            results.append({**p, "score": score})
    results.sort(key=lambda x: x["score"], reverse=True)
    return jsonify({"results": results[:20]})

# ── API: AI (async background-poll architecture) ─────────────────────────────
#
# Flow:
#   1. POST /api/generate  → submits run to Hermes, returns {run_id} immediately
#   2. GET  /api/poll/<id> → frontend polls this every 1s to get status/output
#   3. POST /api/cancel/<id> → user hits Stop, background thread exits cleanly
#
# run_states[run_id] = {
#   "status": "running" | "completed" | "failed" | "cancelled",
#   "output": str,
#   "error":  str,
#   "polls":  int,
#   "elapsed": float,
#   "session_key": str,
#   "input": str,
#   "cancel": threading.Event,
# }
run_states: dict = {}

def _background_poll(run_id: str, hermes_run_id: str, session_key: str, user_input: str):
    """Runs in a daemon thread. Polls Hermes until done, cancelled, or error.
    Handles any status string — never dies silently on unknown statuses.
    """
    DONE_OK  = {"completed", "success", "done", "finished"}
    DONE_ERR = {"failed", "error", "aborted"}
    RUNNING  = {"started", "running", "pending", "queued", "in_progress",
                "processing", "tool_running", "streaming"}

    cancel_evt  = run_states[run_id]["cancel"]
    t_start     = time.time()
    polls       = 0
    last_status = ""
    log.info("[run=%s] background poll started (hermes=%s)", run_id, hermes_run_id)

    try:
        while not cancel_evt.is_set():
            time.sleep(POLL_INTERVAL)
            polls  += 1
            elapsed = time.time() - t_start

            if polls % 30 == 0:
                log.info("[run=%s] heartbeat — %d polls, %.0fs elapsed",
                         run_id, polls, elapsed)

            try:
                sr = requests.get(f"{HERMES_URL}/runs/{hermes_run_id}",
                                  headers=HEADERS, timeout=15)
            except Exception as e:
                log.warning("[run=%s] poll #%d network error: %s", run_id, polls, e)
                continue

            if not sr.ok:
                log.error("[run=%s] poll HTTP %d: %s", run_id, sr.status_code, sr.text[:200])
                run_states[run_id].update(status="failed",
                                          error=f"Poll HTTP {sr.status_code}")
                return

            try:
                d = sr.json()
            except Exception:
                log.warning("[run=%s] bad JSON on poll #%d: %s", run_id, polls, sr.text[:200])
                continue

            status = str(d.get("status", "")).lower().strip()

            if status != last_status:
                log.info("[run=%s] status→%s (%.0fs, %d polls)",
                         run_id, status, elapsed, polls)
                last_status = status

            run_states[run_id]["polls"]   = polls
            run_states[run_id]["elapsed"] = elapsed

            if status in DONE_OK:
                # Try every field name Hermes might use for the output
                output = (d.get("output") or d.get("result") or
                          d.get("content") or d.get("text") or d.get("response") or "")
                if not output:
                    log.warning("[run=%s] completed but output empty — full JSON: %s",
                                run_id, json.dumps(d)[:600])
                else:
                    log.info("[run=%s] done in %.1fs (%d polls), %d chars",
                             run_id, elapsed, polls, len(output))
                try:
                    history = ai_sessions.setdefault(session_key, [])
                    history.append({"role": "user",      "content": user_input})
                    history.append({"role": "assistant", "content": output})
                except Exception as he:
                    log.warning("[run=%s] history write error: %s", run_id, he)
                run_states[run_id].update(status="completed", output=output)
                return

            elif status in DONE_ERR:
                err = (d.get("error") or d.get("message") or
                       d.get("detail") or f"Hermes status: {status}")
                log.error("[run=%s] run failed: %s", run_id, err)
                run_states[run_id].update(status="failed", error=str(err))
                return

            elif status in RUNNING:
                continue

            else:
                # Unknown status — log full response but KEEP POLLING, don't die
                log.warning("[run=%s] unknown status %r — full JSON: %s",
                            run_id, status, json.dumps(d)[:600])
                continue

    except Exception as e:
        log.exception("[run=%s] thread crashed: %s", run_id, e)
        run_states[run_id].update(status="failed", error=f"Polling thread error: {e}")
        return

    elapsed = time.time() - t_start
    log.info("[run=%s] cancelled after %.0fs (%d polls)", run_id, elapsed, polls)
    run_states[run_id]["status"] = "cancelled"



@app.post("/api/generate")
def api_generate():
    """Submit a prompt. Returns {run_id} immediately — no waiting."""
    user = get_current_user()
    if not user:
        return jsonify({"error": "Authentication required"}), 401

    body       = request.get_json(silent=True) or {}
    session_id = body.get("session_id", "default")
    user_input = (body.get("input") or "").strip()
    if not user_input:
        return jsonify({"error": "input is required"}), 400

    session_key = f"{user['id']}:{session_id}"
    history     = ai_sessions.setdefault(session_key, [])

    # Submit to Hermes
    payload = {
        "input":                user_input,
        "conversation_history": history,
        "system_prompt":        state["system_prompt"],
    }
    try:
        r = requests.post(f"{HERMES_URL}/runs", headers=HEADERS,
                          json=payload, timeout=10)
    except requests.exceptions.ConnectionError:
        return jsonify({"error": f"Cannot connect to Hermes at {HERMES_URL}"}), 502
    if not r.ok:
        return jsonify({"error": f"Hermes error {r.status_code}: {r.text}"}), 502

    hermes_run_id = r.json().get("run_id")
    run_id        = str(uuid.uuid4())   # our internal tracking ID

    run_states[run_id] = {
        "status":      "running",
        "output":      "",
        "error":       "",
        "polls":       0,
        "elapsed":     0.0,
        "session_key": session_key,
        "input":       user_input,
        "cancel":      threading.Event(),
    }

    t = threading.Thread(
        target=_background_poll,
        args=(run_id, hermes_run_id, session_key, user_input),
        daemon=True,
    )
    t.start()
    log.info("[run=%s] submitted (hermes_run=%s)", run_id, hermes_run_id)
    return jsonify({"run_id": run_id})


@app.get("/api/poll/<run_id>")
def api_poll(run_id: str):
    """Frontend polls this every 1s. Returns current status + output when done."""
    if not get_current_user():
        return jsonify({"error": "Unauthorized"}), 401
    rs = run_states.get(run_id)
    if not rs:
        return jsonify({"error": "Unknown run_id"}), 404
    resp = {
        "status":  rs["status"],
        "polls":   rs["polls"],
        "elapsed": round(rs["elapsed"], 1),
    }
    if rs["status"] == "completed":
        history = ai_sessions.get(rs["session_key"], [])
        resp["output"]      = rs["output"]
        resp["history_len"] = len(history) // 2
        # Clean up after read
        run_states.pop(run_id, None)
    elif rs["status"] in ("failed", "cancelled"):
        resp["error"] = rs["error"]
        run_states.pop(run_id, None)
    return jsonify(resp)


@app.post("/api/cancel/<run_id>")
def api_cancel(run_id: str):
    """User pressed Stop. Signals the background thread to exit."""
    if not get_current_user():
        return jsonify({"error": "Unauthorized"}), 401
    rs = run_states.get(run_id)
    if not rs:
        return jsonify({"ok": True, "note": "already gone"})
    rs["cancel"].set()
    log.info("[run=%s] cancel signal sent", run_id)
    return jsonify({"ok": True})

@app.delete("/api/session/<session_id>")
def clear_session(session_id: str):
    user = get_current_user()
    key  = f"{user['id']}:{session_id}" if user else session_id
    ai_sessions.pop(key, None)
    return jsonify({"ok": True})

@app.get("/api/system-prompt")
def get_system_prompt():
    return jsonify({"system_prompt": state["system_prompt"]})

@app.put("/api/system-prompt")
def set_system_prompt():
    if not get_current_user():
        return jsonify({"error": "Authentication required"}), 401
    body = request.get_json(silent=True) or {}
    p = (body.get("system_prompt") or "").strip()
    if not p: return jsonify({"error": "empty"}), 400
    state["system_prompt"] = p
    return jsonify({"ok": True})

@app.get("/api/health")
def health():
    return jsonify({"status": "ok", "posts": len(posts_db),
                    "users": len(users_db), "hermes_url": HERMES_URL})

# ── Error pages ───────────────────────────────────────────────────────────────

@app.errorhandler(404)
def not_found(e):
    return render_template("404.html"), 404

# ── Main ──────────────────────────────────────────────────────────────────────
if __name__ == "__main__":
    log.info("=" * 55)
    log.info("  QuillStack Demo — Blog Platform + Auth")
    log.info("  Posts loaded : %d", len(posts_db))
    log.info("  Users loaded : %d", len(users_db))
    log.info("  Hermes URL   : %s", HERMES_URL)
    log.info("  Open         : http://localhost:%d", PORT)
    log.info("=" * 55)
    app.run(host="0.0.0.0", port=PORT, debug=False)
