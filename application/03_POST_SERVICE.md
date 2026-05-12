# 03 — Post Service Build Guide

> **Language**: Go · **Router**: Chi · **DB**: pgx (JSONB content) · **Events**: Kafka (franz-go) · **Media**: Garage S3 (aws-sdk-go-v2)

---

## 1. Project Structure

```
post-service/
├── cmd/main.go
├── internal/
│   ├── config/        config.go
│   ├── db/            postgres.go
│   ├── kafka/         producer.go
│   ├── s3/            garage.go
│   ├── handler/
│   │   ├── create.go
│   │   ├── get.go
│   │   ├── update.go
│   │   ├── delete.go
│   │   ├── media.go
│   │   └── health.go
│   └── model/         post.go
├── Dockerfile
├── go.mod
└── k8s/
    ├── deployment.yaml
    └── service.yaml
```

### Key dependencies

```
github.com/go-chi/chi/v5
github.com/jackc/pgx/v5
github.com/twmb/franz-go/pkg/kgo     // Kafka producer
github.com/aws/aws-sdk-go-v2          // S3 (Garage is S3-compatible)
github.com/google/uuid
```

---

## 2. Model

```go
// internal/model/post.go
package model

import (
    "time"
    "github.com/google/uuid"
)

type Post struct {
    ID          uuid.UUID              `db:"id"           json:"id"`
    AuthorID    uuid.UUID              `db:"author_id"    json:"author_id"`
    Title       string                 `db:"title"        json:"title"`
    Slug        string                 `db:"slug"         json:"slug"`
    Excerpt     string                 `db:"excerpt"      json:"excerpt"`
    Content     map[string]interface{} `db:"content"      json:"content"`  // Tiptap JSON
    ContentText string                 `db:"content_text" json:"content_text"`
    Status      string                 `db:"status"       json:"status"`
    PublishedAt *time.Time             `db:"published_at" json:"published_at,omitempty"`
    DeletedAt   *time.Time             `db:"deleted_at"   json:"deleted_at,omitempty"`
    ViewCount   int64                  `db:"view_count"   json:"view_count"`
    CreatedAt   time.Time              `db:"created_at"   json:"created_at"`
    UpdatedAt   time.Time              `db:"updated_at"   json:"updated_at"`
}
```

---

## 3. Kafka Producer

```go
// internal/kafka/producer.go
package kafka

import (
    "context"
    "encoding/json"
    "os"
    "time"

    "github.com/twmb/franz-go/pkg/kgo"
)

var client *kgo.Client

func Init() error {
    var err error
    client, err = kgo.NewClient(
        kgo.SeedBrokers(os.Getenv("KAFKA_BROKERS")),
    )
    return err
}

type PostEvent struct {
    EventType string      `json:"event_type"`  // published | edited | deleted
    PostID    string      `json:"post_id"`
    AuthorID  string      `json:"author_id"`
    Slug      string      `json:"slug"`
    Title     string      `json:"title"`
    Excerpt   string      `json:"excerpt"`
    Hashtags  []string    `json:"hashtags"`
    PublishedAt *time.Time `json:"published_at,omitempty"`
    Timestamp time.Time   `json:"timestamp"`
}

func Publish(ctx context.Context, topic string, event PostEvent) error {
    payload, err := json.Marshal(event)
    if err != nil {
        return err
    }
    record := &kgo.Record{
        Topic: topic,
        Key:   []byte(event.PostID),
        Value: payload,
    }
    return client.ProduceSync(ctx, record).FirstErr()
}
```

---

## 4. Celebrity Check Helper

```go
// internal/db/postgres.go (excerpt)

// Returns true if author has > 10,000 followers → also emit to feed.invalidate
func IsAuthorCelebrity(ctx context.Context, authorID string) (bool, error) {
    var count int
    err := pool.QueryRow(ctx,
        `SELECT follower_count FROM users WHERE id = $1`, authorID,
    ).Scan(&count)
    return count > 10000, err
}
```

---

## 5. Handlers

### `cmd/main.go`

```go
package main

import (
    "log"
    "net/http"
    "os"

    "github.com/go-chi/chi/v5"
    "github.com/go-chi/chi/v5/middleware"

    "post-service/internal/db"
    "post-service/internal/handler"
    "post-service/internal/kafka"
    "post-service/internal/s3"
)

func main() {
    db.Init(os.Getenv("DATABASE_URL"))
    kafka.Init()
    s3.Init()

    r := chi.NewRouter()
    r.Use(middleware.Logger, middleware.Recoverer)

    r.Get("/healthz/ready", handler.Healthz)

    // JWT middleware applied at gateway (Kong) — service trusts X-User-ID header
    r.Post("/posts",             handler.CreatePost)
    r.Get("/posts/{slug}",       handler.GetPost)
    r.Patch("/posts/{id}",       handler.UpdatePost)
    r.Delete("/posts/{id}",      handler.DeletePost)
    r.Put("/posts/{id}/media",   handler.UploadMedia)

    log.Println("post-service :8080")
    http.ListenAndServe(":8080", r)
}
```

---

### 5.1 `POST /posts` — Create / Publish

```go
// handler/create.go
package handler

import (
    "encoding/json"
    "net/http"
    "strings"
    "time"

    "github.com/google/uuid"
    "post-service/internal/db"
    "post-service/internal/kafka"
)

type createReq struct {
    Title    string                 `json:"title"`
    Excerpt  string                 `json:"excerpt"`
    Content  map[string]interface{} `json:"content"`   // Tiptap JSON doc
    Hashtags []string               `json:"hashtags"`
    Publish  bool                   `json:"publish"`
}

func CreatePost(w http.ResponseWriter, r *http.Request) {
    authorID := r.Header.Get("X-User-ID")   // set by Kong after JWT verify
    var req createReq
    json.NewDecoder(r.Body).Decode(&req)

    slug := slugify(req.Title) + "-" + uuid.NewString()[:8]
    status := "draft"
    var publishedAt *time.Time
    if req.Publish {
        status = "published"
        now := time.Now().UTC()
        publishedAt = &now
    }

    // Extract plain text from Tiptap JSON for FTS / CDC
    contentText := extractText(req.Content)

    post, err := db.CreatePost(r.Context(), db.CreatePostParams{
        AuthorID:    authorID,
        Title:       req.Title,
        Slug:        slug,
        Excerpt:     req.Excerpt,
        Content:     req.Content,
        ContentText: contentText,
        Status:      status,
        PublishedAt: publishedAt,
    })
    if err != nil {
        http.Error(w, "db error", 500)
        return
    }

    // Store hashtags
    db.UpsertHashtags(r.Context(), post.ID.String(), req.Hashtags)

    if req.Publish {
        evt := kafka.PostEvent{
            EventType:   "published",
            PostID:      post.ID.String(),
            AuthorID:    authorID,
            Slug:        slug,
            Title:       req.Title,
            Excerpt:     req.Excerpt,
            Hashtags:    req.Hashtags,
            PublishedAt: publishedAt,
            Timestamp:   time.Now().UTC(),
        }
        kafka.Publish(r.Context(), "post.published", evt)

        // Celebrity check → feed.invalidate
        if celeb, _ := db.IsAuthorCelebrity(r.Context(), authorID); celeb {
            kafka.Publish(r.Context(), "feed.invalidate", evt)
        }
    }

    w.WriteHeader(http.StatusCreated)
    json.NewEncoder(w).Encode(post)
}

func slugify(s string) string {
    s = strings.ToLower(s)
    s = strings.ReplaceAll(s, " ", "-")
    // strip non-alphanumeric (simplified)
    var b strings.Builder
    for _, c := range s {
        if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
            b.WriteRune(c)
        }
    }
    return b.String()
}

// extractText does a depth-first walk of Tiptap doc nodes collecting text
func extractText(doc map[string]interface{}) string {
    var b strings.Builder
    walkTiptap(doc, &b)
    return b.String()
}

func walkTiptap(node map[string]interface{}, b *strings.Builder) {
    if text, ok := node["text"].(string); ok {
        b.WriteString(text)
        b.WriteRune(' ')
    }
    if children, ok := node["content"].([]interface{}); ok {
        for _, child := range children {
            if m, ok := child.(map[string]interface{}); ok {
                walkTiptap(m, b)
            }
        }
    }
}
```

---

### 5.2 `GET /posts/:slug`

```go
// handler/get.go
package handler

import (
    "encoding/json"
    "net/http"

    "github.com/go-chi/chi/v5"
    "post-service/internal/db"
)

func GetPost(w http.ResponseWriter, r *http.Request) {
    slug := chi.URLParam(r, "slug")
    post, err := db.GetPostBySlug(r.Context(), slug)
    if err != nil {
        http.Error(w, "not found", 404)
        return
    }
    // Async view count increment (non-blocking)
    go db.IncrViewCount(r.Context(), post.ID.String())
    json.NewEncoder(w).Encode(post)
}
```

---

### 5.3 `PATCH /posts/:id` — Update / Re-publish

```go
// handler/update.go
package handler

import (
    "encoding/json"
    "net/http"
    "time"

    "github.com/go-chi/chi/v5"
    "post-service/internal/db"
    "post-service/internal/kafka"
)

type updateReq struct {
    Title    *string                 `json:"title"`
    Excerpt  *string                 `json:"excerpt"`
    Content  map[string]interface{}  `json:"content"`
    Hashtags []string                `json:"hashtags"`
    Publish  *bool                   `json:"publish"`
}

func UpdatePost(w http.ResponseWriter, r *http.Request) {
    id       := chi.URLParam(r, "id")
    authorID := r.Header.Get("X-User-ID")
    var req updateReq
    json.NewDecoder(r.Body).Decode(&req)

    post, err := db.UpdatePost(r.Context(), id, authorID, req)
    if err != nil {
        http.Error(w, "update failed", 500)
        return
    }

    if req.Hashtags != nil {
        db.UpsertHashtags(r.Context(), id, req.Hashtags)
    }

    evt := kafka.PostEvent{
        EventType: "edited",
        PostID:    id,
        AuthorID:  authorID,
        Slug:      post.Slug,
        Title:     post.Title,
        Timestamp: time.Now().UTC(),
    }
    kafka.Publish(r.Context(), "post.edited", evt)

    if celeb, _ := db.IsAuthorCelebrity(r.Context(), authorID); celeb {
        kafka.Publish(r.Context(), "feed.invalidate", evt)
    }

    json.NewEncoder(w).Encode(post)
}
```

---

### 5.4 `DELETE /posts/:id` — Soft Delete

```go
// handler/delete.go
package handler

import (
    "net/http"
    "time"

    "github.com/go-chi/chi/v5"
    "post-service/internal/db"
    "post-service/internal/kafka"
)

func DeletePost(w http.ResponseWriter, r *http.Request) {
    id       := chi.URLParam(r, "id")
    authorID := r.Header.Get("X-User-ID")

    // Soft delete: sets status='deleted', deleted_at=now()
    if err := db.SoftDeletePost(r.Context(), id, authorID); err != nil {
        http.Error(w, "delete failed", 500)
        return
    }

    kafka.Publish(r.Context(), "post.deleted", kafka.PostEvent{
        EventType: "deleted",
        PostID:    id,
        AuthorID:  authorID,
        Timestamp: time.Now().UTC(),
    })

    w.WriteHeader(http.StatusNoContent)
}
```

The soft-delete SQL:
```sql
UPDATE posts
   SET status = 'deleted', deleted_at = now(), updated_at = now()
 WHERE id = $1 AND author_id = $2 AND deleted_at IS NULL;
```

All read queries include `WHERE status != 'deleted'` (or `deleted_at IS NULL`).

---

### 5.5 `PUT /posts/:id/media` — Upload to Garage S3

```go
// internal/s3/garage.go
package s3

import (
    "context"
    "os"

    "github.com/aws/aws-sdk-go-v2/aws"
    "github.com/aws/aws-sdk-go-v2/config"
    "github.com/aws/aws-sdk-go-v2/credentials"
    "github.com/aws/aws-sdk-go-v2/service/s3"
)

var Client *s3.Client
const Bucket = "media-uploads"

func Init() {
    cfg, _ := config.LoadDefaultConfig(context.Background(),
        config.WithRegion("garage"),
        config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
            os.Getenv("GARAGE_ACCESS_KEY"),  // GK694be3bd237ccb767d361337
            os.Getenv("GARAGE_SECRET_KEY"),
            "",
        )),
        config.WithEndpointResolverWithOptions(
            aws.EndpointResolverWithOptionsFunc(func(service, region string, opts ...interface{}) (aws.Endpoint, error) {
                return aws.Endpoint{URL: "http://10.128.0.14:3900"}, nil
            }),
        ),
    )
    Client = s3.NewFromConfig(cfg, func(o *s3.Options) {
        o.UsePathStyle = true // Garage requires path-style
    })
}
```

```go
// handler/media.go
package handler

import (
    "fmt"
    "net/http"
    "path/filepath"
    "strings"

    "github.com/go-chi/chi/v5"
    "github.com/google/uuid"
    awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
    "github.com/aws/aws-sdk-go-v2/aws"
    "post-service/internal/s3"
)

func UploadMedia(w http.ResponseWriter, r *http.Request) {
    id       := chi.URLParam(r, "id")
    authorID := r.Header.Get("X-User-ID")

    r.Body = http.MaxBytesReader(w, r.Body, 20<<20) // 20MB limit

    contentType := r.Header.Get("Content-Type")
    ext := extensionFromMime(contentType)
    key := fmt.Sprintf("posts/%s/%s/%s%s", authorID, id, uuid.NewString(), ext)

    _, err := s3.Client.PutObject(r.Context(), &awss3.PutObjectInput{
        Bucket:        aws.String(s3.Bucket),
        Key:           aws.String(key),
        Body:          r.Body,
        ContentType:   aws.String(contentType),
        ContentLength: aws.Int64(r.ContentLength),
    })
    if err != nil {
        http.Error(w, "upload failed", 500)
        return
    }

    mediaURL := fmt.Sprintf("http://10.128.0.14:3900/%s/%s", s3.Bucket, key)
    w.WriteHeader(http.StatusCreated)
    fmt.Fprintf(w, `{"url":%q}`, mediaURL)
}

func extensionFromMime(mime string) string {
    switch {
    case strings.Contains(mime, "jpeg"):
        return ".jpg"
    case strings.Contains(mime, "png"):
        return ".png"
    case strings.Contains(mime, "gif"):
        return ".gif"
    case strings.Contains(mime, "webp"):
        return ".webp"
    default:
        return filepath.Ext(mime)
    }
}
```

---

## 6. DB Layer (key queries)

```go
// internal/db/postgres.go
package db

import (
    "context"
    "encoding/json"
    "os"
    "time"

    "github.com/jackc/pgx/v5/pgxpool"
    "post-service/internal/model"
)

var pool *pgxpool.Pool

func Init(dsn string) {
    var err error
    pool, err = pgxpool.New(context.Background(), dsn)
    if err != nil {
        panic(err)
    }
}

type CreatePostParams struct {
    AuthorID    string
    Title       string
    Slug        string
    Excerpt     string
    Content     map[string]interface{}
    ContentText string
    Status      string
    PublishedAt *time.Time
}

func CreatePost(ctx context.Context, p CreatePostParams) (*model.Post, error) {
    contentJSON, _ := json.Marshal(p.Content)
    row := pool.QueryRow(ctx, `
        INSERT INTO posts (author_id, title, slug, excerpt, content, content_text, status, published_at)
        VALUES ($1,$2,$3,$4,$5::jsonb,$6,$7,$8)
        RETURNING id, author_id, title, slug, excerpt, content, content_text, status,
                  published_at, deleted_at, view_count, created_at, updated_at`,
        p.AuthorID, p.Title, p.Slug, p.Excerpt, contentJSON,
        p.ContentText, p.Status, p.PublishedAt,
    )
    return scanPost(row)
}

func GetPostBySlug(ctx context.Context, slug string) (*model.Post, error) {
    row := pool.QueryRow(ctx, `
        SELECT id, author_id, title, slug, excerpt, content, content_text, status,
               published_at, deleted_at, view_count, created_at, updated_at
          FROM posts
         WHERE slug = $1 AND status != 'deleted'`, slug)
    return scanPost(row)
}

func SoftDeletePost(ctx context.Context, id, authorID string) error {
    _, err := pool.Exec(ctx, `
        UPDATE posts
           SET status = 'deleted', deleted_at = now(), updated_at = now()
         WHERE id = $1 AND author_id = $2 AND deleted_at IS NULL`, id, authorID)
    return err
}

func IncrViewCount(ctx context.Context, id string) {
    pool.Exec(ctx, `UPDATE posts SET view_count = view_count + 1 WHERE id = $1`, id)
}

func UpsertHashtags(ctx context.Context, postID string, names []string) {
    for _, name := range names {
        var tagID int
        pool.QueryRow(ctx, `
            INSERT INTO hashtags (name) VALUES ($1)
            ON CONFLICT (name) DO UPDATE SET post_count = hashtags.post_count + 1
            RETURNING id`, name).Scan(&tagID)
        pool.Exec(ctx, `
            INSERT INTO post_hashtags (post_id, hashtag_id) VALUES ($1,$2)
            ON CONFLICT DO NOTHING`, postID, tagID)
    }
}
```

---

## 7. Event Flow (from section 13.3)

```
CreatePost (publish=true)
    → INSERT posts
    → UpsertHashtags
    → kafka.Publish("post.published", evt)      ← Feed, Embedding, Analytics consume
    → [if celebrity] kafka.Publish("feed.invalidate", evt)

DeletePost
    → UPDATE posts (soft delete)
    → kafka.Publish("post.deleted", evt)        ← Feed removes from sorted sets

UpdatePost
    → UPDATE posts
    → kafka.Publish("post.edited", evt)
    → [if celebrity] kafka.Publish("feed.invalidate", evt)
```

Downstream consumers (other services):
- **Feed Service** — `post.published` → fan-out to `feed:{uid}` sorted sets
- **Embedding Service** — `post.published` → generate vector → write to Milvus
- **Analytics Service** — `post.published`, `post.viewed` → materialized views

---

## 8. Kubernetes Deployment

```yaml
# k8s/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: post-service
  namespace: platform
spec:
  replicas: 2
  selector:
    matchLabels:
      app: post-service
  template:
    metadata:
      labels:
        app: post-service
      annotations:
        sidecar.istio.io/inject: "true"
    spec:
      containers:
      - name: post-service
        image: ghcr.io/your-org/post-service:latest
        ports:
        - containerPort: 8080
        env:
        - name: DATABASE_URL
          value: postgres://platform_user:Platform@2025!@pgbouncer.platform.svc.cluster.local:5432/platform
        - name: KAFKA_BROKERS
          value: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
        - name: GARAGE_ACCESS_KEY
          value: GK694be3bd237ccb767d361337
        - name: GARAGE_SECRET_KEY
          valueFrom:
            secretKeyRef:
              name: garage-credentials
              key: secret_key
        readinessProbe:
          httpGet:
            path: /healthz/ready
            port: 8080
          initialDelaySeconds: 5
          periodSeconds: 10
        livenessProbe:
          httpGet:
            path: /healthz/ready
            port: 8080
          initialDelaySeconds: 10
          periodSeconds: 30
        resources:
          requests:
            cpu: 100m
            memory: 128Mi
          limits:
            cpu: 500m
            memory: 256Mi
---
apiVersion: v1
kind: Service
metadata:
  name: post-service
  namespace: platform
spec:
  selector:
    app: post-service
  ports:
  - port: 80
    targetPort: 8080
```

---

## Quick Reference

| Endpoint | Method | Kafka topic(s) emitted |
|---|---|---|
| `/posts` | POST | `post.published` (+ `feed.invalidate` if celeb) |
| `/posts/{slug}` | GET | — |
| `/posts/{id}` | PATCH | `post.edited` (+ `feed.invalidate` if celeb) |
| `/posts/{id}` | DELETE | `post.deleted` |
| `/posts/{id}/media` | PUT | — (Garage S3) |
| `/healthz/ready` | GET | — |

**Garage S3 details**:
- Endpoint: `http://10.128.0.14:3900`
- Bucket: `media-uploads`
- Key prefix: `posts/{author_id}/{post_id}/{uuid}.{ext}`
- Path-style addressing required (`UsePathStyle: true`)
