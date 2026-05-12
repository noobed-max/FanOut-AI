# 09 — Frontend Build Guide

> **Stack**: Next.js 14 (App Router) · TypeScript · Tiptap editor · Tailwind CSS
> **API entry point**: All `fetch()` calls → Kong Gateway (Nginx → Kong → microservices)

---

## 1. Project Scaffold

```bash
npx create-next-app@latest quillstack-frontend \
  --typescript \
  --tailwind \
  --eslint \
  --app \
  --src-dir \
  --import-alias "@/*"

cd quillstack-frontend

# Tiptap
npm install @tiptap/react @tiptap/pm @tiptap/starter-kit \
  @tiptap/extension-image @tiptap/extension-placeholder \
  @tiptap/extension-character-count

# Auth / data fetching
npm install js-cookie @types/js-cookie swr

# WebSocket
npm install --save-dev @types/ws
```

---

## 2. Project Structure

```
src/
├── app/
│   ├── layout.tsx                  (root layout — auth provider)
│   ├── page.tsx                    (redirect to /feed)
│   ├── login/page.tsx
│   ├── register/page.tsx
│   ├── feed/page.tsx
│   ├── post/[slug]/page.tsx
│   ├── dashboard/page.tsx
│   └── search/page.tsx
├── components/
│   ├── Editor/
│   │   ├── TiptapEditor.tsx
│   │   ├── AIToolbar.tsx
│   │   └── MediaUpload.tsx
│   ├── Feed/
│   │   ├── FeedList.tsx
│   │   ├── PostCard.tsx
│   │   └── InfiniteScroll.tsx
│   └── Search/
│       └── SearchBar.tsx
├── lib/
│   ├── api.ts                      (fetch wrapper — all calls via Kong)
│   ├── auth.ts                     (JWT cookie helpers)
│   └── ws.ts                       (WebSocket client)
└── middleware.ts                   (protect routes — redirect if no cookie)
```

---

## 3. Environment Variables

```bash
# .env.local
NEXT_PUBLIC_API_URL=https://api.yourdomain.com   # Nginx → Kong external IP
NEXT_PUBLIC_WS_URL=wss://api.yourdomain.com/ws

# Server-side only (not exposed to browser)
API_INTERNAL_URL=http://kong-kong-proxy.kong.svc.cluster.local:8000
```

---

## 4. API Client

```ts
// src/lib/api.ts
const BASE = process.env.NEXT_PUBLIC_API_URL;

export async function apiFetch<T>(
  path: string,
  options: RequestInit = {}
): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    ...options,
    credentials: "include",  // send httpOnly cookie with JWT
    headers: {
      "Content-Type": "application/json",
      ...options.headers,
    },
  });

  if (res.status === 401) {
    // Try refresh
    const refreshed = await fetch(`${BASE}/auth/refresh`, {
      method: "POST",
      credentials: "include",
    });
    if (!refreshed.ok) {
      window.location.href = "/login";
      throw new Error("Session expired");
    }
    // Retry original request
    return apiFetch(path, options);
  }

  if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
  return res.json();
}
```

---

## 5. Auth Flow

JWT stored as `httpOnly` cookie — the Auth Service sets it via `Set-Cookie` on login/register response. The browser automatically sends it on every request (`credentials: "include"`).

```ts
// src/lib/auth.ts
export async function login(email: string, password: string) {
  const res = await fetch(`${process.env.NEXT_PUBLIC_API_URL}/auth/login`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email, password }),
  });
  if (!res.ok) throw new Error("Login failed");
  return res.json(); // { access_token, refresh_token }
}

export async function logout() {
  await fetch(`${process.env.NEXT_PUBLIC_API_URL}/auth/logout`, {
    method: "POST",
    credentials: "include",
  });
  window.location.href = "/login";
}
```

```ts
// src/middleware.ts — protect routes
import { NextRequest, NextResponse } from "next/server";

const PUBLIC = ["/login", "/register", "/post"];

export function middleware(req: NextRequest) {
  const token = req.cookies.get("access_token");
  const isPublic = PUBLIC.some((p) => req.nextUrl.pathname.startsWith(p));

  if (!token && !isPublic) {
    return NextResponse.redirect(new URL("/login", req.url));
  }
  return NextResponse.next();
}

export const config = { matcher: ["/((?!_next|favicon.ico).*)"] };
```

---

## 6. Feed Page — Infinite Scroll + WebSocket

```tsx
// src/app/feed/page.tsx
"use client";
import { useEffect, useRef, useState, useCallback } from "react";
import { apiFetch } from "@/lib/api";
import PostCard from "@/components/Feed/PostCard";
import { createFeedWS } from "@/lib/ws";

interface Post {
  post_id: string; title: string; slug: string;
  excerpt: string; author_name: string;
  published_at: number; hashtags: string;
}

export default function FeedPage() {
  const [posts, setPosts] = useState<Post[]>([]);
  const [cursor, setCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [hasMore, setHasMore] = useState(true);
  const observer = useRef<IntersectionObserver | null>(null);
  const lastRef = useRef<HTMLDivElement | null>(null);

  const loadMore = useCallback(async () => {
    if (loading || !hasMore) return;
    setLoading(true);
    try {
      const url = cursor ? `/feed?cursor=${cursor}&limit=20` : "/feed?limit=20";
      const data = await apiFetch<{ posts: Post[]; next_cursor: string }>(url);
      setPosts((p) => [...p, ...data.posts]);
      setCursor(data.next_cursor || null);
      if (!data.next_cursor) setHasMore(false);
    } finally {
      setLoading(false);
    }
  }, [cursor, loading, hasMore]);

  // Intersection observer for infinite scroll
  useEffect(() => {
    if (observer.current) observer.current.disconnect();
    observer.current = new IntersectionObserver((entries) => {
      if (entries[0].isIntersecting) loadMore();
    });
    if (lastRef.current) observer.current.observe(lastRef.current);
  }, [loadMore]);

  // Initial load
  useEffect(() => { loadMore(); }, []); // eslint-disable-line

  // WebSocket — real-time new post notifications
  useEffect(() => {
    const ws = createFeedWS((newPost: Post) => {
      setPosts((p) => [newPost, ...p]);
    });
    return () => ws.close();
  }, []);

  return (
    <div className="max-w-2xl mx-auto py-8 px-4">
      <h1 className="text-2xl font-bold mb-6">Your Feed</h1>
      {posts.map((p) => <PostCard key={p.post_id} post={p} />)}
      {loading && <p className="text-center text-gray-400 py-4">Loading…</p>}
      <div ref={lastRef} />
    </div>
  );
}
```

```ts
// src/lib/ws.ts
export function createFeedWS(onPost: (post: unknown) => void) {
  const ws = new WebSocket(process.env.NEXT_PUBLIC_WS_URL!);
  ws.onmessage = (e) => {
    try {
      const msg = JSON.parse(e.data);
      if (msg.type === "new_post") onPost(msg.post);
    } catch {}
  };
  ws.onclose = () => setTimeout(() => createFeedWS(onPost), 3000); // reconnect
  return ws;
}
```

---

## 7. Tiptap Editor + AI Generate

```tsx
// src/components/Editor/TiptapEditor.tsx
"use client";
import { useEditor, EditorContent } from "@tiptap/react";
import StarterKit from "@tiptap/starter-kit";
import Image from "@tiptap/extension-image";
import Placeholder from "@tiptap/extension-placeholder";
import AIToolbar from "./AIToolbar";

interface Props {
  content?: object;
  onChange: (json: object) => void;
}

export default function TiptapEditor({ content, onChange }: Props) {
  const editor = useEditor({
    extensions: [
      StarterKit,
      Image,
      Placeholder.configure({ placeholder: "Start writing…" }),
    ],
    content: content ?? { type: "doc", content: [] },
    onUpdate: ({ editor }) => onChange(editor.getJSON()),
  });

  if (!editor) return null;

  return (
    <div className="border rounded-lg overflow-hidden">
      <AIToolbar editor={editor} />
      <EditorContent
        editor={editor}
        className="prose max-w-none p-4 min-h-[400px] focus:outline-none"
      />
    </div>
  );
}
```

```tsx
// src/components/Editor/AIToolbar.tsx
"use client";
import { Editor } from "@tiptap/react";
import { useState } from "react";
import { apiFetch } from "@/lib/api";

export default function AIToolbar({ editor }: { editor: Editor }) {
  const [generating, setGenerating] = useState(false);
  const [prompt, setPrompt] = useState("");

  async function handleGenerate() {
    if (!prompt.trim()) return;
    setGenerating(true);
    try {
      // POST to /ai/generate via Kong → Hermes
      const { request_id } = await apiFetch<{ request_id: string }>(
        "/ai/generate",
        { method: "POST", body: JSON.stringify({ prompt }) }
      );

      // Poll ai-results (Hermes publishes result to Kafka → Post Service → WS push)
      // Simple polling fallback — in production use WebSocket notification
      let result: string | null = null;
      for (let i = 0; i < 30; i++) {
        await new Promise((r) => setTimeout(r, 2000));
        const check = await apiFetch<{ status: string; content?: string }>(
          `/ai/result/${request_id}`
        );
        if (check.status === "done" && check.content) {
          result = check.content;
          break;
        }
      }

      if (result) {
        editor.commands.insertContent(result);
      }
    } finally {
      setGenerating(false);
    }
  }

  return (
    <div className="flex items-center gap-2 border-b px-3 py-2 bg-gray-50">
      <input
        className="flex-1 text-sm border rounded px-2 py-1"
        placeholder="Describe what to generate…"
        value={prompt}
        onChange={(e) => setPrompt(e.target.value)}
        onKeyDown={(e) => e.key === "Enter" && handleGenerate()}
      />
      <button
        onClick={handleGenerate}
        disabled={generating}
        className="text-sm bg-indigo-600 text-white px-3 py-1 rounded disabled:opacity-50"
      >
        {generating ? "Generating…" : "✨ AI Generate"}
      </button>
      {/* Tiptap toolbar buttons */}
      <button onClick={() => editor.chain().focus().toggleBold().run()}
        className={editor.isActive("bold") ? "font-bold text-indigo-600" : ""}>B</button>
      <button onClick={() => editor.chain().focus().toggleItalic().run()}
        className={editor.isActive("italic") ? "italic text-indigo-600" : ""}>I</button>
      <button onClick={() => editor.chain().focus().toggleHeading({ level: 2 }).run()}>H2</button>
      <button onClick={() => editor.chain().focus().toggleBulletList().run()}>•</button>
    </div>
  );
}
```

---

## 8. Image Upload (Garage S3)

```tsx
// src/components/Editor/MediaUpload.tsx
"use client";
import { useRef } from "react";

interface Props {
  postId: string;
  onUploaded: (url: string) => void;
}

export default function MediaUpload({ postId, onUploaded }: Props) {
  const ref = useRef<HTMLInputElement>(null);

  async function handleFile(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;

    // Stream directly to PUT /posts/:id/media — Kong routes to post-service
    // post-service streams to Garage S3
    const res = await fetch(
      `${process.env.NEXT_PUBLIC_API_URL}/posts/${postId}/media`,
      {
        method: "PUT",
        credentials: "include",
        headers: { "Content-Type": file.type },
        body: file,
      }
    );
    const { url } = await res.json();
    onUploaded(url);
  }

  return (
    <>
      <button
        onClick={() => ref.current?.click()}
        className="text-sm text-gray-500 hover:text-indigo-600"
      >
        📎 Upload image
      </button>
      <input ref={ref} type="file" accept="image/*" className="hidden" onChange={handleFile} />
    </>
  );
}
```

---

## 9. Search Page — Debounced

```tsx
// src/app/search/page.tsx
"use client";
import { useState, useEffect } from "react";
import { apiFetch } from "@/lib/api";
import PostCard from "@/components/Feed/PostCard";

export default function SearchPage() {
  const [q, setQ] = useState("");
  const [hashtag, setHashtag] = useState("");
  const [results, setResults] = useState<unknown[]>([]);
  const [loading, setLoading] = useState(false);

  // Debounce: wait 400ms after typing stops
  useEffect(() => {
    if (!q.trim()) { setResults([]); return; }
    const timer = setTimeout(async () => {
      setLoading(true);
      try {
        const params = new URLSearchParams({ q });
        if (hashtag) params.set("hashtag", hashtag);
        const data = await apiFetch<{ results: unknown[] }>(`/search?${params}`);
        setResults(data.results ?? []);
      } finally {
        setLoading(false);
      }
    }, 400);
    return () => clearTimeout(timer);
  }, [q, hashtag]);

  return (
    <div className="max-w-2xl mx-auto py-8 px-4">
      <h1 className="text-2xl font-bold mb-4">Search</h1>
      <input
        className="w-full border rounded-lg px-4 py-2 mb-3 text-lg"
        placeholder="Search posts, topics…"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        autoFocus
      />
      <input
        className="border rounded px-3 py-1 text-sm mb-6"
        placeholder="#hashtag"
        value={hashtag}
        onChange={(e) => setHashtag(e.target.value.replace("#", ""))}
      />
      {loading && <p className="text-gray-400">Searching…</p>}
      {results.map((r: any) => (
        <div key={r.PostID} className="border-b py-3">
          <a href={`/post/${r.Slug}`} className="font-semibold hover:underline">{r.Title}</a>
          <p className="text-sm text-gray-500 mt-1">Score: {r.FinalScore?.toFixed(3)}</p>
        </div>
      ))}
    </div>
  );
}
```

---

## 10. Key Pages (skeleton)

### `/login`
```tsx
// src/app/login/page.tsx
"use client";
import { useState } from "react";
import { login } from "@/lib/auth";
import { useRouter } from "next/navigation";

export default function LoginPage() {
  const [email, setEmail] = useState(""); const [password, setPassword] = useState("");
  const [error, setError] = useState(""); const router = useRouter();

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    try { await login(email, password); router.push("/feed"); }
    catch { setError("Invalid credentials"); }
  }

  return (
    <div className="min-h-screen flex items-center justify-center">
      <form onSubmit={submit} className="w-full max-w-sm space-y-4 p-8 border rounded-xl shadow">
        <h1 className="text-2xl font-bold text-center">Sign in</h1>
        {error && <p className="text-red-500 text-sm">{error}</p>}
        <input className="w-full border rounded px-3 py-2" type="email"
          placeholder="Email" value={email} onChange={(e) => setEmail(e.target.value)} required />
        <input className="w-full border rounded px-3 py-2" type="password"
          placeholder="Password" value={password} onChange={(e) => setPassword(e.target.value)} required />
        <button className="w-full bg-indigo-600 text-white rounded py-2 font-medium">Sign in</button>
        <p className="text-sm text-center">
          <a href="/register" className="text-indigo-600 hover:underline">Create account</a>
        </p>
      </form>
    </div>
  );
}
```

### `/post/[slug]`
```tsx
// src/app/post/[slug]/page.tsx
import { apiFetch } from "@/lib/api";     // server component — no "use client"

export default async function PostPage({ params }: { params: { slug: string } }) {
  const post = await apiFetch<any>(`/posts/${params.slug}`);
  return (
    <article className="max-w-2xl mx-auto py-10 px-4 prose">
      <h1>{post.title}</h1>
      <p className="text-gray-500 text-sm">by {post.author_name} · {new Date(post.published_at).toLocaleDateString()}</p>
      {/* Render Tiptap JSON — use @tiptap/html generateHTML on server */}
      <div dangerouslySetInnerHTML={{ __html: post.content_html ?? "" }} />
    </article>
  );
}
```

---

## 11. Kubernetes Manifests

```yaml
# k8s/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: frontend
  namespace: platform
spec:
  replicas: 2
  selector:
    matchLabels:
      app: frontend
  template:
    metadata:
      labels:
        app: frontend
      annotations:
        sidecar.istio.io/inject: "true"
    spec:
      containers:
      - name: frontend
        image: ghcr.io/your-org/quillstack-frontend:latest
        ports:
        - containerPort: 3000
        env:
        - name: NEXT_PUBLIC_API_URL
          value: https://api.yourdomain.com
        - name: NEXT_PUBLIC_WS_URL
          value: wss://api.yourdomain.com/ws
        readinessProbe:
          httpGet:
            path: /api/health
            port: 3000
          initialDelaySeconds: 10
          periodSeconds: 10
        resources:
          requests:
            cpu: 100m
            memory: 256Mi
          limits:
            cpu: 500m
            memory: 512Mi
---
apiVersion: v1
kind: Service
metadata:
  name: frontend
  namespace: platform
spec:
  selector:
    app: frontend
  ports:
  - port: 80
    targetPort: 3000
---
# Nginx Ingress → frontend (separate from API ingress)
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: frontend-ingress
  namespace: platform
  annotations:
    kubernetes.io/ingress.class: nginx
    nginx.ingress.kubernetes.io/ssl-redirect: "true"
    cert-manager.io/cluster-issuer: letsencrypt-prod
spec:
  tls:
  - hosts: [app.yourdomain.com]
    secretName: frontend-tls
  rules:
  - host: app.yourdomain.com
    http:
      paths:
      - path: /
        pathType: Prefix
        backend:
          service:
            name: frontend
            port:
              number: 80
```

---

## 12. Next.js Config

```ts
// next.config.ts
import type { NextConfig } from "next";

const config: NextConfig = {
  output: "standalone",   // optimized Docker image
  images: {
    remotePatterns: [
      { protocol: "http", hostname: "10.128.0.14", port: "3900" },  // Garage S3
      { protocol: "https", hostname: "api.yourdomain.com" },
    ],
  },
  async rewrites() {
    return [
      // Server-side API calls use internal Kong URL (no external hop)
      {
        source: "/api/internal/:path*",
        destination: `http://kong-kong-proxy.kong.svc.cluster.local:8000/:path*`,
      },
    ];
  },
};

export default config;
```

---

## Quick Reference

| Page | Route | Auth |
|---|---|---|
| Login | `/login` | ❌ |
| Register | `/register` | ❌ |
| Feed | `/feed` | ✅ cookie |
| Post | `/post/[slug]` | ❌ (public) |
| Dashboard | `/dashboard` | ✅ cookie |
| Search | `/search` | ✅ cookie |

**All API calls**: `fetch(NEXT_PUBLIC_API_URL + path, { credentials: "include" })`  
**JWT**: httpOnly cookie set by auth-service `Set-Cookie` header (not accessible to JS)  
**Refresh**: auto-triggered in `apiFetch` on 401 → POST `/auth/refresh` → retry original request  
**Image uploads**: PUT `/posts/:id/media` → Kong → post-service → Garage S3 stream (no presigned URL needed — service handles S3 directly)
