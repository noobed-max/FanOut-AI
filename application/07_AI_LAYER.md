# 07 — AI Layer Build Guide

> **Components**: Hermes Agent Pool · In-cluster Embedding Client (Go) · Embedding Service (Colab Python notebook)

---

## 1. LLM Backend — Pluggable Design

Both modes use the identical OpenAI SDK call. Switch by writing two Valkey keys:

| Key | Mode A (Gemini) | Mode B (vLLM Colab) |
|---|---|---|
| `llm:endpoint:current` | `https://generativelanguage.googleapis.com/v1beta/openai` | `https://xxxx.ngrok-free.app` |
| `llm:api_key:current` | Gemini API key | vLLM bearer token (or empty) |

**Mode selection rule**: if `llm:api_key:current` contains a vLLM bearer token AND `llm:endpoint:current` is a non-Google URL → vLLM mode. Otherwise → Gemini. In practice: just set the two keys correctly; Hermes doesn't care which backend it's talking to.

**Set Gemini (one-time)**:
```bash
kubectl exec -n valkey -it valkey-0 -- valkey-cli -a Valkey@2025! \
  SET llm:endpoint:current "https://generativelanguage.googleapis.com/v1beta/openai"

kubectl exec -n valkey -it valkey-0 -- valkey-cli -a Valkey@2025! \
  SET llm:api_key:current "YOUR_GEMINI_API_KEY"
```

**Switch to vLLM (each Colab session)**:
```python
r.set("llm:endpoint:current", ngrok_url)
r.set("llm:api_key:current",  vllm_bearer_token)  # or "" if no auth
```

---

## 2. Hermes Agent Pool

### 2.1 Overview

Hermes is a **standalone application** with its own agent runtime. You install it manually on the node (or build its Docker image), configure the API server with an API key, then the cluster wires everything around it via init containers and KEDA.

---

### 2.1a Manual Hermes Setup

```bash
# Install Hermes (adjust binary name/path per actual release)
curl -fsSL https://github.com/your-org/hermes/releases/latest/download/hermes-linux-amd64 \
  -o /usr/local/bin/hermes
chmod +x /usr/local/bin/hermes

# Create config directory
mkdir -p ~/.hermes

# Write .env — API key is test123 for now
cat > ~/.hermes/.env <<EOF
HERMES_API_KEY=test123
LLM_ENDPOINT=https://generativelanguage.googleapis.com/v1beta/openai
LLM_API_KEY=YOUR_GEMINI_API_KEY
HERMES_LOG_LEVEL=info
EOF

# Start Hermes in API server (gateway) mode
hermes gateway --port 8642 --config ~/.hermes/.env

# Verify it's running
curl -H "Authorization: Bearer test123" http://127.0.0.1:8642/healthz
```

> In Kubernetes, the init container writes this `.env` automatically — see §2.2.

---

### 2.1b Hermes REST API Reference

Based on the API client pattern (poll-based async runs):

#### Start a run

```http
POST /v1/runs
Authorization: Bearer test123
Content-Type: application/json

{
  "input": "Write a README for a Go HTTP server",
  "conversation_history": [
    {"role": "user",      "content": "<previous user message>"},
    {"role": "assistant", "content": "<previous assistant reply>"}
  ]
}
```

**Response**:
```json
{ "run_id": "run_abc123" }
```

#### Poll run status

```http
GET /v1/runs/{run_id}
Authorization: Bearer test123
```

**Response** (polling every 5s until `status` ≠ `started`/`running`):
```json
{
  "run_id": "run_abc123",
  "status": "completed",
  "output": "# My Go HTTP Server\n\n..."
}
```

| `status` | Meaning |
|---|---|
| `started` | Run queued, not yet picked up |
| `running` | Agent actively processing |
| `completed` | `output` field contains the result |
| `failed` | `error` field contains the reason |

#### Reference Python client (local testing)

```python
import requests, time

HERMES_API_URL = "http://127.0.0.1:8642/v1"
HEADERS = {"Authorization": "Bearer test123", "Content-Type": "application/json"}

def run_hermes(user_input: str, history: list) -> str:
    resp = requests.post(f"{HERMES_API_URL}/runs",
        headers=HEADERS,
        json={"input": user_input, "conversation_history": history})
    run_id = resp.json()["run_id"]

    while True:
        time.sleep(5)
        s = requests.get(f"{HERMES_API_URL}/runs/{run_id}", headers=HEADERS).json()
        if s["status"] == "completed":
            return s["output"]
        if s["status"] == "failed":
            raise RuntimeError(s.get("error", "unknown"))
```

---

### 2.1c System Prefix Prompt

This prefix is **prepended to the first message of every user session**. It constrains Hermes to act as a documentation writer only.

```
SYSTEM PROMPT (prepend to input on session start):

You are a technical documentation assistant. Your ONLY job is to produce content
formatted as GitHub-flavoured Markdown / README files.

STRICT RULES — you must follow all of these without exception:

1. OUTPUT FORMAT: Every response must be valid Markdown. Use headings, code blocks,
   tables, and lists as appropriate. Never respond in plain prose paragraphs without
   structure. Never output JSON, XML, or any non-Markdown format.

2. SCOPE: You only write README documentation, technical guides, API references,
   setup instructions, and changelog entries. You do not answer general questions,
   engage in conversation, write code to be run, or perform any task that is not
   producing a Markdown document.

3. RESEARCH: Before writing any technical claim, version number, library name, or
   API detail, you MUST use your browser tool to verify it from the official
   documentation or source repository. Do not rely on training knowledge for
   specific version numbers or API signatures — look them up.

4. NO FILE WRITES: You are strictly prohibited from writing, saving, or creating
   any file on any filesystem or storage system. You only output text to the
   conversation. The user is responsible for saving the output.

5. NO SIDE EFFECTS: Do not execute commands, make API calls (other than browser
   lookups for research), or interact with any system outside of producing text.

If a user asks you to do anything outside of writing Markdown documentation,
respond only with:
> I can only produce Markdown documentation. Please describe the document you need.
```

In the platform, this prefix is stored in Valkey and prepended by the Post Service before calling Hermes:

```bash
# Store prefix prompt in Valkey (set once at platform setup)
kubectl exec -n valkey -it valkey-0 -- valkey-cli -a Valkey@2025! \
  SET hermes:system_prompt "$(cat prefix_prompt.txt)"
```

The Post Service reads `hermes:system_prompt` and prepends it to the `input` field on the **first message** of each session only.

---

### 2.1d Per-User Session Management

#### Design

Each logged-in user gets their own **ephemeral AI session** when they open the editor AI panel:
- Session is stored in **Valkey only** — not PostgreSQL (no persistence needed)
- Session key holds the full `conversation_history` array
- Session **expires immediately** when the user closes the panel (explicit DELETE) or after 30 minutes of inactivity (TTL)
- If the session expires and the user sends another message, a new session starts (history reset)

#### Valkey Session Keys

| Key | Type | TTL | Value |
|---|---|---|---|
| `ai_session:{user_id}` | String (JSON) | 30 min (sliding) | `[{"role":"user","content":"..."},...]` conversation_history array |
| `hermes:system_prompt` | String | none | System prefix prompt text |

Sliding TTL: refreshed on every message exchange.

#### Session Flow

```
User opens AI panel
  → POST /ai/session/start  (Post Service)
  → Valkey: SET ai_session:{user_id} "[]" EX 1800
  → Returns: { "session_active": true }

User sends message
  → POST /ai/generate  { "input": "..." }
  → Post Service:
      1. GET ai_session:{user_id}  → history []
      2. If history is empty: prepend system_prompt to input
      3. POST hermes /v1/runs { input, conversation_history: history }
      4. Poll GET /v1/runs/{run_id} until completed
      5. Append user+assistant turns to history
      6. SET ai_session:{user_id} <updated_history> EX 1800  (refresh TTL)
      7. Return output to client

User closes panel / logs out
  → DELETE /ai/session  (Post Service)
  → Valkey: DEL ai_session:{user_id}
```

#### Post Service Endpoints (additions to 03_POST_SERVICE)

```go
// POST /ai/session/start — create ephemeral session
func StartAISession(w http.ResponseWriter, r *http.Request) {
    userID := r.Header.Get("X-User-ID")
    rdb.Set(r.Context(), "ai_session:"+userID, "[]", 30*time.Minute)
    w.WriteHeader(http.StatusCreated)
    json.NewEncoder(w).Encode(map[string]bool{"session_active": true})
}

// DELETE /ai/session — destroy session immediately
func EndAISession(w http.ResponseWriter, r *http.Request) {
    userID := r.Header.Get("X-User-ID")
    rdb.Del(r.Context(), "ai_session:"+userID)
    w.WriteHeader(http.StatusNoContent)
}

// POST /ai/generate — main chat endpoint
func GenerateAI(w http.ResponseWriter, r *http.Request) {
    userID := r.Header.Get("X-User-ID")
    var req struct{ Input string `json:"input"` }
    json.NewDecoder(r.Body).Decode(&req)

    ctx := r.Context()

    // Load history from Valkey
    raw, _ := rdb.Get(ctx, "ai_session:"+userID).Result()
    var history []map[string]string
    json.Unmarshal([]byte(raw), &history)

    input := req.Input
    // Prepend system prompt on first message
    if len(history) == 0 {
        prefix, _ := rdb.Get(ctx, "hermes:system_prompt").Result()
        if prefix != "" {
            input = prefix + "\n\n" + input
        }
    }

    // Call Hermes REST API
    payload, _ := json.Marshal(map[string]interface{}{
        "input":                input,
        "conversation_history": history,
    })
    hermesURL := os.Getenv("HERMES_ADDR") // http://hermes-agent.platform.svc.cluster.local:8642
    resp, err := http.Post(hermesURL+"/v1/runs",
        "application/json", bytes.NewReader(payload))
    // ... (set Authorization header with Hermes API key)
    if err != nil { http.Error(w, "hermes unavailable", 503); return }

    var runResp struct{ RunID string `json:"run_id"` }
    json.NewDecoder(resp.Body).Decode(&runResp)
    resp.Body.Close()

    // Poll until completed (max 60s)
    output := pollHermesRun(ctx, hermesURL, runResp.RunID)

    // Update history + refresh TTL
    history = append(history,
        map[string]string{"role": "user",      "content": req.Input},
        map[string]string{"role": "assistant", "content": output},
    )
    updated, _ := json.Marshal(history)
    rdb.Set(ctx, "ai_session:"+userID, updated, 30*time.Minute)

    json.NewEncoder(w).Encode(map[string]string{"output": output})
}

func pollHermesRun(ctx context.Context, base, runID string) string {
    for i := 0; i < 12; i++ {  // 12 × 5s = 60s max
        time.Sleep(5 * time.Second)
        resp, err := http.Get(base + "/v1/runs/" + runID)
        if err != nil { continue }
        var s struct {
            Status string `json:"status"`
            Output string `json:"output"`
            Error  string `json:"error"`
        }
        json.NewDecoder(resp.Body).Decode(&s)
        resp.Body.Close()
        if s.Status == "completed" { return s.Output }
        if s.Status == "failed"    { return "Error: " + s.Error }
    }
    return "Request timed out."
}
```

#### No PostgreSQL changes needed

Sessions are intentionally ephemeral — Valkey TTL is the only persistence. No `ai_sessions` table is required. If you later need audit logging of AI interactions, add:

```sql
-- Optional: V5__ai_audit.sql (only if audit trail needed)
CREATE TABLE ai_audit_log (
    id          UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID        NOT NULL REFERENCES users(id),
    input_hash  TEXT        NOT NULL,  -- SHA-256 of user input (no raw PII stored)
    model_used  TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

But by default, no DB writes — Valkey only.

### 2.2 Startup: Fetch API Key from OpenBao

The init container fetches `llm:api_key:current` from Valkey (not OpenBao directly for the key — OpenBao stores the Gemini API key as a static secret; at startup the init script picks whichever is active):

```bash
#!/bin/sh
# /scripts/hermes-init.sh — runs as init container

VALKEY_ADDR="valkey.valkey.svc.cluster.local:6379"

# Read current LLM endpoint and key from Valkey
ENDPOINT=$(redis-cli -h valkey.valkey.svc.cluster.local -a "$VALKEY_PASSWORD" GET llm:endpoint:current)
API_KEY=$(redis-cli  -h valkey.valkey.svc.cluster.local -a "$VALKEY_PASSWORD" GET llm:api_key:current)

# If no API key in Valkey (vLLM not started), fall back to Gemini key from OpenBao
if [ -z "$API_KEY" ] || [ "$API_KEY" = "(nil)" ]; then
  ENDPOINT="https://generativelanguage.googleapis.com/v1beta/openai"
  # OpenBao agent has already written gemini api key to /vault/secrets/gemini_key
  API_KEY=$(cat /vault/secrets/gemini_key)
fi

mkdir -p /root/.hermes
cat > /root/.hermes/.env <<EOF
LLM_ENDPOINT=${ENDPOINT}
LLM_API_KEY=${API_KEY}
KAFKA_BROKERS=${KAFKA_BROKERS}
AI_REQUESTS_TOPIC=ai-requests
AI_RESULTS_TOPIC=ai-results
HERMES_LOG_LEVEL=info
EOF

echo "Hermes env written. Endpoint: ${ENDPOINT}"
```

### 2.3 Kubernetes Deployment (with OpenBao Agent Sidecar)

```yaml
# k8s/hermes-deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: hermes-agent
  namespace: platform
spec:
  replicas: 1   # KEDA manages scaling
  selector:
    matchLabels:
      app: hermes-agent
  template:
    metadata:
      labels:
        app: hermes-agent
      annotations:
        sidecar.istio.io/inject: "true"
        vault.hashicorp.com/agent-inject: "true"
        vault.hashicorp.com/role: "hermes-agent"
        vault.hashicorp.com/agent-inject-secret-gemini_key: "secret/data/llm/api_key"
        vault.hashicorp.com/agent-inject-template-gemini_key: |
          {{- with secret "secret/data/llm/api_key" -}}
          {{ .Data.data.gemini_api_key }}
          {{- end }}
    spec:
      serviceAccountName: hermes-agent
      initContainers:
      - name: hermes-init
        image: redis:7-alpine   # has redis-cli
        command: ["/bin/sh", "/scripts/hermes-init.sh"]
        env:
        - name: VALKEY_PASSWORD
          value: Valkey@2025!
        - name: KAFKA_BROKERS
          value: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
        volumeMounts:
        - name: hermes-env
          mountPath: /root/.hermes
        - name: init-script
          mountPath: /scripts
        - name: vault-secrets
          mountPath: /vault/secrets
      containers:
      - name: hermes-agent
        image: ghcr.io/your-org/hermes:latest
        command: ["hermes", "gateway"]   # API server mode
        env:
        - name: HERMES_CONFIG
          value: /root/.hermes/.env
        volumeMounts:
        - name: hermes-env
          mountPath: /root/.hermes
        - name: vault-secrets
          mountPath: /vault/secrets
        readinessProbe:
          httpGet:
            path: /healthz
            port: 8642
          initialDelaySeconds: 10
          periodSeconds: 15
        resources:
          requests:
            cpu: 200m
            memory: 256Mi
          limits:
            cpu: 1000m
            memory: 512Mi
      volumes:
      - name: hermes-env
        emptyDir: {}
      - name: init-script
        configMap:
          name: hermes-init-script
          defaultMode: 0755
      - name: vault-secrets
        emptyDir:
          medium: Memory
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: hermes-init-script
  namespace: platform
data:
  hermes-init.sh: |
    #!/bin/sh
    ENDPOINT=$(redis-cli -h valkey.valkey.svc.cluster.local -a "$VALKEY_PASSWORD" GET llm:endpoint:current)
    API_KEY=$(redis-cli  -h valkey.valkey.svc.cluster.local -a "$VALKEY_PASSWORD" GET llm:api_key:current)
    if [ -z "$API_KEY" ] || [ "$API_KEY" = "(nil)" ]; then
      ENDPOINT="https://generativelanguage.googleapis.com/v1beta/openai"
      API_KEY=$(cat /vault/secrets/gemini_key 2>/dev/null || echo "")
    fi
    mkdir -p /root/.hermes
    printf "LLM_ENDPOINT=%s\nLLM_API_KEY=%s\nKAFKA_BROKERS=%s\n" \
      "$ENDPOINT" "$API_KEY" "$KAFKA_BROKERS" > /root/.hermes/.env
    echo "Init done. Endpoint: $ENDPOINT"
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: hermes-agent
  namespace: platform
---
apiVersion: v1
kind: Service
metadata:
  name: hermes-agent
  namespace: platform
spec:
  selector:
    app: hermes-agent
  ports:
  - port: 8642
    targetPort: 8642
```

### 2.4 OpenBao Setup (one-time)

```bash
# Store Gemini key in OpenBao
bao kv put secret/llm/api_key gemini_api_key=YOUR_GEMINI_API_KEY

# Create policy
bao policy write hermes-agent-policy - <<EOF
path "secret/data/llm/*" { capabilities = ["read"] }
EOF

# Bind K8s service account
bao write auth/kubernetes/role/hermes-agent \
  bound_service_account_names=hermes-agent \
  bound_service_account_namespaces=platform \
  policies=hermes-agent-policy \
  ttl=1h
```

### 2.5 KEDA ScaledObject

```yaml
# k8s/hermes-keda.yaml
apiVersion: keda.sh/v1alpha1
kind: ScaledObject
metadata:
  name: hermes-scaler
  namespace: platform
spec:
  scaleTargetRef:
    name: hermes-agent
  minReplicaCount: 1
  maxReplicaCount: 20
  triggers:
  - type: kafka
    metadata:
      bootstrapServers: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
      consumerGroup: hermes-agents
      topic: ai-requests
      lagThreshold: "5"   # 1 replica per 5 queued messages
```

---

## 3. Embedding Service — Colab Notebook

> Run this notebook on **Colab T4 GPU** (or Kaggle). Separate from the LLM notebook.

### `embedding_server.ipynb` — complete runnable code

```python
# Cell 1 — Install dependencies
!pip install -q sentence-transformers flask pyngrok redis

# Cell 2 — Load E5-large-v2 on GPU
from sentence_transformers import SentenceTransformer
import torch

device = "cuda" if torch.cuda.is_available() else "cpu"
print(f"Device: {device}")

model = SentenceTransformer("intfloat/e5-large-v2", device=device)
print("Model loaded. Embedding dim:", model.get_sentence_embedding_dimension())

# Cell 3 — Flask embedding server
from flask import Flask, request, jsonify
import numpy as np

app = Flask(__name__)

@app.route("/embed", methods=["POST"])
def embed():
    data = request.json
    text = data.get("text", "")
    # E5 models expect "query: " or "passage: " prefix
    prefix = data.get("prefix", "query")
    vec = model.encode(f"{prefix}: {text}", normalize_embeddings=True)
    return jsonify({"embedding": vec.tolist(), "dim": len(vec)})

@app.route("/health", methods=["GET"])
def health():
    return jsonify({"status": "ok", "device": device})

@app.route("/embed_batch", methods=["POST"])
def embed_batch():
    data = request.json
    texts = data.get("texts", [])
    prefix = data.get("prefix", "passage")
    prefixed = [f"{prefix}: {t}" for t in texts]
    vecs = model.encode(prefixed, normalize_embeddings=True, batch_size=32)
    return jsonify({"embeddings": vecs.tolist()})

# Cell 4 — Start ngrok tunnel + register URL in Valkey
import threading
import redis
from pyngrok import ngrok

# Set your ngrok authtoken (get free token at ngrok.com)
NGROK_TOKEN    = "YOUR_NGROK_TOKEN"          # replace
VALKEY_HOST    = "YOUR_GCP_EXTERNAL_IP"      # replace — NodePort or port-forward
VALKEY_PORT    = 6379
VALKEY_PASS    = "Valkey@2025!"

ngrok.set_auth_token(NGROK_TOKEN)
public_url = ngrok.connect(5000).public_url
print(f"Embedding server: {public_url}")

# Register in Valkey
r = redis.Redis(host=VALKEY_HOST, port=VALKEY_PORT, password=VALKEY_PASS, decode_responses=True)
r.set("embed:endpoint:current", public_url)
print(f"Registered embed:endpoint:current = {public_url}")

# Cell 5 — Run Flask (blocks — keep cell running)
app.run(host="0.0.0.0", port=5000)
```

---

## 4. In-cluster Embedding Client (Go service)

### 4.1 Project Structure

```
embedding-client/
├── cmd/main.go
├── internal/
│   ├── embed/        client.go       (HTTP → Colab, Valkey cache, TF-IDF fallback)
│   ├── milvus/       writer.go       (write vectors to Milvus)
│   ├── kafka/
│   │   ├── consumer_published.go     (post.published → embed → Milvus)
│   │   └── consumer_requested.go    (embed.requested → on-demand embed)
│   └── cache/        valkey.go
├── Dockerfile
├── go.mod
└── k8s/
    ├── deployment.yaml
    └── keda-scaledobject.yaml
```

### 4.2 Embedding Client with Fallback

```go
// internal/embed/client.go
package embed

import (
    "bytes"
    "context"
    "crypto/md5"
    "encoding/json"
    "fmt"
    "math"
    "net/http"
    "strings"
    "sync"
    "time"

    "github.com/redis/go-redis/v9"
)

var (
    mu         sync.RWMutex
    currentURL string
    httpClient = &http.Client{Timeout: 8 * time.Second}
    rdb        *redis.Client
)

func Init(r *redis.Client) {
    rdb = r
    poll()
    go func() {
        for range time.Tick(30 * time.Second) { poll() }
    }()
}

func poll() {
    url, err := rdb.Get(context.Background(), "embed:endpoint:current").Result()
    if err == nil && url != "" {
        mu.Lock(); currentURL = url; mu.Unlock()
    }
}

// Embed returns a normalised float32 vector for text.
// Order: Valkey cache → Colab HTTP → TF-IDF fallback
func Embed(ctx context.Context, text string) ([]float32, error) {
    cacheKey := fmt.Sprintf("embed:%x", md5.Sum([]byte(text)))

    // Cache hit
    if b, err := rdb.Get(ctx, cacheKey).Bytes(); err == nil {
        var vec []float32
        if json.Unmarshal(b, &vec) == nil {
            return vec, nil
        }
    }

    // Colab HTTP
    mu.RLock(); url := currentURL; mu.RUnlock()
    if url != "" {
        if vec, err := callColab(ctx, url+"/embed", text); err == nil {
            cacheVec(ctx, cacheKey, vec)
            return vec, nil
        }
    }

    // Fallback: TF-IDF (sparse, 384-dim hash projection)
    return tfidfFallback(text), nil
}

func callColab(ctx context.Context, url, text string) ([]float32, error) {
    body, _ := json.Marshal(map[string]string{"text": text, "prefix": "query"})
    req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
    req.Header.Set("Content-Type", "application/json")
    resp, err := httpClient.Do(req)
    if err != nil {
        return nil, err
    }
    defer resp.Body.Close()
    var r struct{ Embedding []float32 `json:"embedding"` }
    if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
        return nil, err
    }
    return r.Embedding, nil
}

func cacheVec(ctx context.Context, key string, vec []float32) {
    if b, err := json.Marshal(vec); err == nil {
        rdb.Set(ctx, key, b, time.Hour)
    }
}

// tfidfFallback: simple hash-based 384-dim projection (sparse, not semantic)
// Only used when Colab is unreachable. Degrades search quality but keeps writes flowing.
func tfidfFallback(text string) []float32 {
    vec := make([]float32, 384)
    for _, word := range strings.Fields(strings.ToLower(text)) {
        h := fnv32(word)
        idx := h % 384
        vec[idx] += 1.0
    }
    // L2 normalise
    var norm float32
    for _, v := range vec { norm += v * v }
    norm = float32(math.Sqrt(float64(norm)))
    if norm > 0 {
        for i := range vec { vec[i] /= norm }
    }
    return vec
}

func fnv32(s string) uint32 {
    h := uint32(2166136261)
    for i := 0; i < len(s); i++ {
        h ^= uint32(s[i]); h *= 16777619
    }
    return h
}
```

### 4.3 Kafka Consumers

```go
// internal/kafka/consumer_published.go
package kafka

import (
    "context"
    "encoding/json"
    "log"
    "os"

    "github.com/twmb/franz-go/pkg/kgo"
    "embedding-client/internal/embed"
    "embedding-client/internal/milvus"
)

type PostEvent struct {
    PostID      string   `json:"post_id"`
    AuthorID    string   `json:"author_id"`
    ContentText string   `json:"content_text"`
    HashtagIDs  []int32  `json:"hashtag_ids"`
    PublishedAt int64    `json:"published_at"`
}

func RunPublishedConsumer(ctx context.Context) {
    cl, _ := kgo.NewClient(
        kgo.SeedBrokers(os.Getenv("KAFKA_BROKERS")),
        kgo.ConsumerGroup("embedding-published-workers"),
        kgo.ConsumeTopics("post.published"),
    )
    defer cl.Close()

    for {
        fetches := cl.PollFetches(ctx)
        fetches.EachRecord(func(rec *kgo.Record) {
            var evt PostEvent
            if err := json.Unmarshal(rec.Value, &evt); err != nil {
                return
            }
            vec, err := embed.Embed(ctx, evt.ContentText)
            if err != nil {
                log.Printf("embed failed for %s: %v", evt.PostID, err)
                return
            }
            if err := milvus.UpsertVector(ctx, milvus.PostVector{
                PostID:      evt.PostID,
                AuthorID:    evt.AuthorID,
                HashtagIDs:  evt.HashtagIDs,
                PublishedAt: evt.PublishedAt,
                Embedding:   vec,
            }); err != nil {
                log.Printf("milvus write failed: %v", err)
            }
        })
        cl.AllowRebalance()
    }
}
```

```go
// internal/kafka/consumer_requested.go
package kafka

import (
    "context"
    "encoding/json"
    "log"
    "os"

    "github.com/twmb/franz-go/pkg/kgo"
    "embedding-client/internal/embed"
)

type EmbedRequest struct {
    RequestID string `json:"request_id"`
    Text      string `json:"text"`
}

func RunRequestedConsumer(ctx context.Context) {
    cl, _ := kgo.NewClient(
        kgo.SeedBrokers(os.Getenv("KAFKA_BROKERS")),
        kgo.ConsumerGroup("embed-requested-workers"),
        kgo.ConsumeTopics("embed.requested"),
    )
    defer cl.Close()

    for {
        fetches := cl.PollFetches(ctx)
        fetches.EachRecord(func(rec *kgo.Record) {
            var req EmbedRequest
            if err := json.Unmarshal(rec.Value, &req); err != nil {
                return
            }
            // Result cached in Valkey — caller reads embed:{md5(text)}
            if _, err := embed.Embed(ctx, req.Text); err != nil {
                log.Printf("on-demand embed failed: %v", err)
            }
        })
        cl.AllowRebalance()
    }
}
```

### 4.4 Milvus Writer

```go
// internal/milvus/writer.go
package milvus

import (
    "context"
    "os"

    "github.com/milvus-io/milvus-sdk-go/v2/client"
    "github.com/milvus-io/milvus-sdk-go/v2/entity"
)

var mc client.Client

func Init() error {
    var err error
    mc, err = client.NewClient(context.Background(), client.Config{
        Address: os.Getenv("MILVUS_ADDR"),
    })
    return err
}

type PostVector struct {
    PostID      string
    AuthorID    string
    HashtagIDs  []int32
    PublishedAt int64
    Embedding   []float32
}

func UpsertVector(ctx context.Context, pv PostVector) error {
    _, err := mc.Upsert(ctx, "posts", "",
        entity.NewColumnVarChar("post_id",    []string{pv.PostID}),
        entity.NewColumnVarChar("author_id",  []string{pv.AuthorID}),
        entity.NewColumnInt64("published_at", []int64{pv.PublishedAt}),
        entity.NewColumnFloatVector("embedding", 384, [][]float32{pv.Embedding}),
    )
    return err
}
```

### 4.5 `cmd/main.go`

```go
package main

import (
    "context"
    "log"
    "os"

    "github.com/redis/go-redis/v9"
    "embedding-client/internal/embed"
    "embedding-client/internal/kafka"
    "embedding-client/internal/milvus"
)

func main() {
    rdb := redis.NewClient(&redis.Options{
        Addr:     os.Getenv("VALKEY_ADDR"),
        Password: os.Getenv("VALKEY_PASSWORD"),
    })
    embed.Init(rdb)
    milvus.Init()

    ctx := context.Background()
    go kafka.RunPublishedConsumer(ctx)
    go kafka.RunRequestedConsumer(ctx)

    log.Println("embedding-client running")
    select {} // block forever — all work in goroutines
}
```

### 4.6 Kubernetes Manifests

```yaml
# k8s/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: embedding-client
  namespace: platform
spec:
  replicas: 1
  selector:
    matchLabels:
      app: embedding-client
  template:
    metadata:
      labels:
        app: embedding-client
      annotations:
        sidecar.istio.io/inject: "true"
    spec:
      containers:
      - name: embedding-client
        image: ghcr.io/your-org/embedding-client:latest
        env:
        - name: VALKEY_ADDR
          value: valkey.valkey.svc.cluster.local:6379
        - name: VALKEY_PASSWORD
          value: Valkey@2025!
        - name: KAFKA_BROKERS
          value: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
        - name: MILVUS_ADDR
          value: milvus.milvus.svc.cluster.local:19530
        resources:
          requests:
            cpu: 100m
            memory: 128Mi
          limits:
            cpu: 500m
            memory: 256Mi
---
apiVersion: keda.sh/v1alpha1
kind: ScaledObject
metadata:
  name: embedding-client-scaler
  namespace: platform
spec:
  scaleTargetRef:
    name: embedding-client
  minReplicaCount: 1
  maxReplicaCount: 5
  triggers:
  - type: kafka
    metadata:
      bootstrapServers: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
      consumerGroup: embed-requested-workers
      topic: embed.requested
      lagThreshold: "10"
```

---

## 5. Colab Setup Guide

### 5.1 Expose Valkey Externally

**Option A — NodePort** (persistent, survives pod restarts):
```bash
kubectl patch svc valkey -n valkey -p \
  '{"spec":{"type":"NodePort","ports":[{"port":6379,"nodePort":32379}]}}'
# Then use GCP VM external IP + port 32379
```

**Option B — port-forward** (dev only, dies when terminal closes):
```bash
kubectl port-forward -n valkey svc/valkey 6379:6379 --address 0.0.0.0
```

In the Colab notebook, set:
```python
VALKEY_HOST = "YOUR_GCP_EXTERNAL_IP"
VALKEY_PORT = 32379   # NodePort, or 6379 if port-forwarding
```

### 5.2 Verify Registration

```bash
kubectl exec -n valkey -it valkey-0 -- \
  valkey-cli -a Valkey@2025! GET embed:endpoint:current
# Expected: https://xxxx.ngrok-free.app
```

### 5.3 URL Rotation on Notebook Restart

Every time the Colab notebook restarts, ngrok assigns a **new URL**. The notebook's Cell 4 automatically registers the new URL in Valkey. The in-cluster embedding client polls `embed:endpoint:current` every 30s and picks it up with no manual intervention.

```
Notebook restart → new ngrok URL → Cell 4 runs → SET embed:endpoint:current → 
embedding-client polls in 30s → resumes embedding calls
```

---

## Quick Reference

| Component | Key detail |
|---|---|
| Hermes API key (dev) | `test123` — set in `~/.hermes/.env` as `HERMES_API_KEY` |
| Hermes start command | `hermes gateway --port 8642 --config ~/.hermes/.env` |
| Hermes API base | `http://hermes-agent.platform.svc.cluster.local:8642/v1` |
| Start run | `POST /v1/runs` with `input` + `conversation_history` |
| Poll run | `GET /v1/runs/{run_id}` every 5s until `status=completed` |
| System prompt stored | `hermes:system_prompt` in Valkey (no TTL) |
| User session key | `ai_session:{user_id}` in Valkey, TTL 30 min (sliding) |
| Session start | `POST /ai/session/start` → creates empty history in Valkey |
| Session end | `DELETE /ai/session` → immediate DEL from Valkey |
| LLM mode switching | Init script: Valkey keys → if empty, OpenBao Gemini key |
| LLM fallback rule | No `llm:api_key:current` in Valkey → use Gemini from OpenBao |
| Embed endpoint | `embed:endpoint:current` in Valkey, polled every 30s |
| Embed cache | `embed:{md5(text)}` TTL=1h |
| Embed fallback | TF-IDF hash projection (384-dim) — keeps Milvus writes flowing |
| Colab → cluster | Valkey NodePort `32379` on GCP external IP |
