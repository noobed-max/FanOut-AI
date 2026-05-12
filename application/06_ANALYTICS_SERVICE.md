# 06 — Analytics Service Build Guide

> **Language**: Go · **Router**: Chi · **Events**: Kafka (franz-go) · **Cache**: Valkey (INCR + HyperLogLog) · **DB**: PostgreSQL materialized views (60s refresh)

---

## 1. Project Structure

```
analytics-service/
├── cmd/main.go
├── internal/
│   ├── config/      config.go
│   ├── db/          postgres.go        (mat. views + refresh job)
│   ├── cache/       valkey.go          (INCR counters, PFADD HLL)
│   ├── kafka/
│   │   ├── consumer_viewed.go          (post.viewed)
│   │   └── consumer_published.go       (post.published)
│   └── handler/
│       ├── post_stats.go
│       ├── trending.go
│       └── health.go
├── Dockerfile
├── go.mod
└── k8s/
    ├── deployment.yaml
    ├── service.yaml
    └── keda-scaledobject.yaml
```

---

## 2. PostgreSQL — Materialized Views

Add to Flyway as `V3__analytics_views.sql`:

```sql
-- V3__analytics_views.sql

-- Per-post stats
CREATE MATERIALIZED VIEW post_stats AS
SELECT
    p.id                                          AS post_id,
    p.author_id,
    p.title,
    p.slug,
    p.view_count,
    p.published_at,
    COUNT(DISTINCT ph.hashtag_id)                 AS hashtag_count,
    EXTRACT(EPOCH FROM (now() - p.published_at))  AS age_seconds
FROM posts p
LEFT JOIN post_hashtags ph ON ph.post_id = p.id
WHERE p.status = 'published'
GROUP BY p.id
WITH DATA;

CREATE UNIQUE INDEX ON post_stats(post_id);

-- Hashtag trending: post count per hashtag in last 24h
CREATE MATERIALIZED VIEW hashtag_trending AS
SELECT
    h.id,
    h.name,
    COUNT(ph.post_id) AS recent_post_count
FROM hashtags h
JOIN post_hashtags ph ON ph.hashtag_id = h.id
JOIN posts p ON p.id = ph.post_id
WHERE p.published_at > now() - interval '24 hours'
  AND p.status = 'published'
GROUP BY h.id, h.name
ORDER BY recent_post_count DESC
WITH DATA;

CREATE UNIQUE INDEX ON hashtag_trending(id);
```

### Refresh Job (goroutine, every 60s)

```go
// internal/db/postgres.go
package db

import (
    "context"
    "log"
    "time"

    "github.com/jackc/pgx/v5/pgxpool"
)

var pool *pgxpool.Pool

func Init(dsn string) {
    var err error
    pool, err = pgxpool.New(context.Background(), dsn)
    if err != nil {
        panic(err)
    }
}

// StartMatViewRefresher runs REFRESH MATERIALIZED VIEW CONCURRENTLY every 60s
func StartMatViewRefresher(ctx context.Context) {
    views := []string{"post_stats", "hashtag_trending"}
    ticker := time.NewTicker(60 * time.Second)
    for {
        select {
        case <-ticker.C:
            for _, v := range views {
                if _, err := pool.Exec(ctx,
                    "REFRESH MATERIALIZED VIEW CONCURRENTLY "+v); err != nil {
                    log.Printf("refresh %s failed: %v", v, err)
                }
            }
        case <-ctx.Done():
            return
        }
    }
}
```

---

## 3. Valkey — Counters + HyperLogLog

```go
// internal/cache/valkey.go
package cache

import (
    "context"
    "fmt"
    "time"

    "github.com/redis/go-redis/v9"
)

var rdb *redis.Client

func Init(addr, password string) {
    rdb = redis.NewClient(&redis.Options{
        Addr:     addr,
        Password: password,
    })
}

// IncrViewCount — real-time view counter (INCR)
func IncrViewCount(ctx context.Context, postID string) {
    rdb.Incr(ctx, fmt.Sprintf("view:%s", postID))
}

// GetViewCount — live counter (may be ahead of PG mat. view)
func GetViewCount(ctx context.Context, postID string) int64 {
    n, _ := rdb.Get(ctx, fmt.Sprintf("view:%s", postID)).Int64()
    return n
}

// TrackUniqueVisitor — HyperLogLog per post per UTC day
// Key: unique:{post_id}:{YYYY-MM-DD}
func TrackUniqueVisitor(ctx context.Context, postID, userID string) {
    key := fmt.Sprintf("unique:%s:%s", postID, time.Now().UTC().Format("2006-01-02"))
    pipe := rdb.Pipeline()
    pipe.PFAdd(ctx, key, userID)
    pipe.Expire(ctx, key, 8*24*time.Hour) // keep 8 days
    pipe.Exec(ctx)
}

// UniqueVisitorCount — PFCOUNT estimate
func UniqueVisitorCount(ctx context.Context, postID string) int64 {
    key := fmt.Sprintf("unique:%s:%s", postID, time.Now().UTC().Format("2006-01-02"))
    n, _ := rdb.PFCount(ctx, key).Result()
    return n
}

// IncrGlobalFeedScore — update feed:global sorted set score on view
// Used by Feed Service for trending injection
func IncrGlobalFeedScore(ctx context.Context, postID string, publishedAt float64) {
    rdb.ZIncrBy(ctx, "feed:global", 1, postID)
}
```

---

## 4. Kafka Consumers

### 4.1 `post.viewed` → counters

```go
// internal/kafka/consumer_viewed.go
package kafka

import (
    "context"
    "encoding/json"
    "os"

    "github.com/twmb/franz-go/pkg/kgo"
    "analytics-service/internal/cache"
    "analytics-service/internal/db"
)

type ViewedEvent struct {
    PostID      string  `json:"post_id"`
    UserID      string  `json:"user_id"`
    PublishedAt float64 `json:"published_at"`
}

func RunViewedConsumer(ctx context.Context) {
    cl, _ := kgo.NewClient(
        kgo.SeedBrokers(os.Getenv("KAFKA_BROKERS")),
        kgo.ConsumerGroup("analytics-viewed-workers"),
        kgo.ConsumeTopics("post.viewed"),
    )
    defer cl.Close()

    for {
        fetches := cl.PollFetches(ctx)
        fetches.EachRecord(func(rec *kgo.Record) {
            var evt ViewedEvent
            if err := json.Unmarshal(rec.Value, &evt); err != nil {
                return
            }
            // Real-time Valkey counters
            cache.IncrViewCount(ctx, evt.PostID)
            cache.TrackUniqueVisitor(ctx, evt.PostID, evt.UserID)
            cache.IncrGlobalFeedScore(ctx, evt.PostID, evt.PublishedAt)

            // Persist view_count to PostgreSQL (batched via DB INCR, not per-event)
            db.IncrPostViewCount(ctx, evt.PostID)
        })
        cl.AllowRebalance()
    }
}
```

### 4.2 `post.published` → author stats

```go
// internal/kafka/consumer_published.go
package kafka

import (
    "context"
    "encoding/json"
    "os"

    "github.com/twmb/franz-go/pkg/kgo"
    "analytics-service/internal/db"
)

type PublishedEvent struct {
    PostID   string   `json:"post_id"`
    AuthorID string   `json:"author_id"`
    Hashtags []string `json:"hashtags"`
}

func RunPublishedConsumer(ctx context.Context) {
    cl, _ := kgo.NewClient(
        kgo.SeedBrokers(os.Getenv("KAFKA_BROKERS")),
        kgo.ConsumerGroup("analytics-published-workers"),
        kgo.ConsumeTopics("post.published"),
    )
    defer cl.Close()

    for {
        fetches := cl.PollFetches(ctx)
        fetches.EachRecord(func(rec *kgo.Record) {
            var evt PublishedEvent
            if err := json.Unmarshal(rec.Value, &evt); err != nil {
                return
            }
            // Increment hashtag post_count in PostgreSQL
            db.IncrHashtagCounts(ctx, evt.Hashtags)
        })
        cl.AllowRebalance()
    }
}
```

---

## 5. DB Layer

```go
// internal/db/postgres.go (additional functions)

func IncrPostViewCount(ctx context.Context, postID string) {
    pool.Exec(ctx,
        `UPDATE posts SET view_count = view_count + 1 WHERE id = $1`, postID)
}

func IncrHashtagCounts(ctx context.Context, names []string) {
    for _, name := range names {
        pool.Exec(ctx,
            `UPDATE hashtags SET post_count = post_count + 1 WHERE name = $1`, name)
    }
}

type PostStat struct {
    PostID       string  `json:"post_id"`
    Title        string  `json:"title"`
    Slug         string  `json:"slug"`
    ViewCount    int64   `json:"view_count"`
    HashtagCount int     `json:"hashtag_count"`
    PublishedAt  string  `json:"published_at"`
}

func GetPostStat(ctx context.Context, postID string) (*PostStat, error) {
    row := pool.QueryRow(ctx, `
        SELECT post_id, title, slug, view_count, hashtag_count, published_at
          FROM post_stats WHERE post_id = $1`, postID)
    var s PostStat
    err := row.Scan(&s.PostID, &s.Title, &s.Slug,
        &s.ViewCount, &s.HashtagCount, &s.PublishedAt)
    return &s, err
}

type TrendingHashtag struct {
    ID              int    `json:"id"`
    Name            string `json:"name"`
    RecentPostCount int    `json:"recent_post_count"`
}

func GetTrendingHashtags(ctx context.Context, limit int) ([]TrendingHashtag, error) {
    rows, err := pool.Query(ctx, `
        SELECT id, name, recent_post_count
          FROM hashtag_trending
         ORDER BY recent_post_count DESC
         LIMIT $1`, limit)
    if err != nil {
        return nil, err
    }
    defer rows.Close()
    var out []TrendingHashtag
    for rows.Next() {
        var h TrendingHashtag
        rows.Scan(&h.ID, &h.Name, &h.RecentPostCount)
        out = append(out, h)
    }
    return out, nil
}
```

---

## 6. Handlers

### `GET /analytics/post/:id`

```go
// handler/post_stats.go
package handler

import (
    "encoding/json"
    "net/http"

    "github.com/go-chi/chi/v5"
    "analytics-service/internal/cache"
    "analytics-service/internal/db"
)

func GetPostStats(w http.ResponseWriter, r *http.Request) {
    id := chi.URLParam(r, "id")

    stat, err := db.GetPostStat(r.Context(), id)
    if err != nil {
        http.Error(w, "not found", 404)
        return
    }

    // Overlay live Valkey counter (may be ahead of 60s mat. view)
    liveViews   := cache.GetViewCount(r.Context(), id)
    uniqueToday := cache.UniqueVisitorCount(r.Context(), id)
    if liveViews > stat.ViewCount {
        stat.ViewCount = liveViews
    }

    json.NewEncoder(w).Encode(map[string]interface{}{
        "post":           stat,
        "unique_today":   uniqueToday,
    })
}
```

### `GET /analytics/trending/hashtags`

```go
// handler/trending.go
package handler

import (
    "encoding/json"
    "net/http"

    "analytics-service/internal/db"
)

func GetTrendingHashtags(w http.ResponseWriter, r *http.Request) {
    tags, err := db.GetTrendingHashtags(r.Context(), 20)
    if err != nil {
        http.Error(w, "db error", 500)
        return
    }
    json.NewEncoder(w).Encode(map[string]interface{}{
        "hashtags": tags,
        "window":   "24h",
    })
}
```

---

## 7. `cmd/main.go`

```go
package main

import (
    "context"
    "log"
    "net/http"
    "os"

    "github.com/go-chi/chi/v5"
    "github.com/go-chi/chi/v5/middleware"

    "analytics-service/internal/cache"
    "analytics-service/internal/db"
    "analytics-service/internal/handler"
    "analytics-service/internal/kafka"
)

func main() {
    ctx := context.Background()

    db.Init(os.Getenv("DATABASE_URL"))
    cache.Init(os.Getenv("VALKEY_ADDR"), os.Getenv("VALKEY_PASSWORD"))

    go db.StartMatViewRefresher(ctx)
    go kafka.RunViewedConsumer(ctx)
    go kafka.RunPublishedConsumer(ctx)

    r := chi.NewRouter()
    r.Use(middleware.Logger, middleware.Recoverer)
    r.Get("/healthz/ready",                  handler.Healthz)
    r.Get("/analytics/post/{id}",            handler.GetPostStats)
    r.Get("/analytics/trending/hashtags",    handler.GetTrendingHashtags)

    log.Println("analytics-service :8080")
    http.ListenAndServe(":8080", r)
}
```

---

## 8. Kubernetes Manifests

### Deployment

```yaml
# k8s/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: analytics-service
  namespace: platform
spec:
  replicas: 1
  selector:
    matchLabels:
      app: analytics-service
  template:
    metadata:
      labels:
        app: analytics-service
      annotations:
        sidecar.istio.io/inject: "true"
    spec:
      containers:
      - name: analytics-service
        image: ghcr.io/your-org/analytics-service:latest
        ports:
        - containerPort: 8080
        env:
        - name: DATABASE_URL
          value: postgres://platform_user:Platform@2025!@pgbouncer.platform.svc.cluster.local:5432/platform
        - name: VALKEY_ADDR
          value: valkey.valkey.svc.cluster.local:6379
        - name: VALKEY_PASSWORD
          value: Valkey@2025!
        - name: KAFKA_BROKERS
          value: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
        readinessProbe:
          httpGet:
            path: /healthz/ready
            port: 8080
          initialDelaySeconds: 5
          periodSeconds: 10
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
  name: analytics-service
  namespace: platform
spec:
  selector:
    app: analytics-service
  ports:
  - port: 80
    targetPort: 8080
```

### KEDA ScaledObject

```yaml
# k8s/keda-scaledobject.yaml
apiVersion: keda.sh/v1alpha1
kind: ScaledObject
metadata:
  name: analytics-service-scaler
  namespace: platform
spec:
  scaleTargetRef:
    name: analytics-service
  minReplicaCount: 1
  maxReplicaCount: 8
  triggers:
  - type: kafka
    metadata:
      bootstrapServers: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
      consumerGroup: analytics-viewed-workers
      topic: post.viewed
      lagThreshold: "100"
```

---

## Quick Reference

| Endpoint | Source |
|---|---|
| `GET /analytics/post/:id` | `post_stats` mat. view + live Valkey INCR overlay |
| `GET /analytics/trending/hashtags` | `hashtag_trending` mat. view (top 20, last 24h) |

**Valkey keys**:

| Key | Op | TTL |
|---|---|---|
| `view:{post_id}` | `INCR` | none (persistent) |
| `unique:{post_id}:{YYYY-MM-DD}` | `PFADD` / `PFCOUNT` | 8 days |
| `feed:global` | `ZINCRBY` (score++) | none |

**Consumers**:

| Topic | Group | Action |
|---|---|---|
| `post.viewed` | `analytics-viewed-workers` | INCR + PFADD + ZINCRBY + PG view_count++ |
| `post.published` | `analytics-published-workers` | hashtag post_count++ |

**Mat. view refresh**: `REFRESH MATERIALIZED VIEW CONCURRENTLY` every 60s via goroutine ticker. `CONCURRENTLY` requires the unique index — reads never blocked.
