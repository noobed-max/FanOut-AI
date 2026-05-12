# 04 — Feed Service Build Guide

> **Language**: Go · **Router**: Chi · **Cache**: Valkey (go-redis pipelines) · **Events**: Kafka (franz-go) · **DB**: pgx (read replica fallback)
> **P99 target**: < 25ms (cache-hit path) · **Max capacity**: 50 pods × 3k req/s = **150k feed req/s**

---

## 1. Project Structure

```
feed-service/
├── cmd/main.go
├── internal/
│   ├── config/      config.go
│   ├── db/          postgres.go        (read replica — fallback only)
│   ├── cache/       valkey.go          (pipelines)
│   ├── kafka/
│   │   ├── consumer_published.go      (post.published fan-out)
│   │   └── consumer_invalidate.go     (feed.invalidate → author:posts)
│   ├── handler/
│   │   ├── feed.go                    (GET /feed)
│   │   └── health.go
│   └── fanout/      fanout.go          (celebrity threshold logic)
├── Dockerfile
├── go.mod
└── k8s/
    ├── deployment.yaml
    ├── service.yaml
    ├── pdb.yaml
    └── keda-scaledobject.yaml
```

### Key dependencies

```
github.com/go-chi/chi/v5
github.com/redis/go-redis/v9     // pipeline support
github.com/twmb/franz-go/pkg/kgo
github.com/jackc/pgx/v5
```

---

## 2. `cmd/main.go`

```go
package main

import (
    "context"
    "log"
    "net/http"
    "os"

    "github.com/go-chi/chi/v5"
    "github.com/go-chi/chi/v5/middleware"

    "feed-service/internal/cache"
    "feed-service/internal/db"
    "feed-service/internal/handler"
    "feed-service/internal/kafka"
)

func main() {
    cache.Init(os.Getenv("VALKEY_ADDR"), os.Getenv("VALKEY_PASSWORD"))
    db.Init(os.Getenv("DATABASE_RO_URL"))  // read replica only

    go kafka.RunPublishedConsumer(context.Background())
    go kafka.RunInvalidateConsumer(context.Background())

    r := chi.NewRouter()
    r.Use(middleware.Logger, middleware.Recoverer)
    r.Get("/healthz/ready", handler.Healthz)
    r.Get("/feed", handler.GetFeed)

    log.Println("feed-service :8080")
    http.ListenAndServe(":8080", r)
}
```

---

## 3. GET /feed — Full 7-Step Read Path (section 7.3)

```go
// handler/feed.go
package handler

import (
    "encoding/json"
    "net/http"
    "sort"
    "strconv"
    "strings"
    "time"

    "feed-service/internal/cache"
    "feed-service/internal/db"
)

const defaultLimit = 20

func GetFeed(w http.ResponseWriter, r *http.Request) {
    userID  := r.Header.Get("X-User-ID")  // injected by Kong
    cursor  := r.URL.Query().Get("cursor") // unix ms timestamp string; "" = now
    limitS  := r.URL.Query().Get("limit")

    limit := defaultLimit
    if n, err := strconv.Atoi(limitS); err == nil && n > 0 && n <= 50 {
        limit = n
    }

    cursorTS := time.Now().UnixMilli()
    if cursor != "" {
        if ts, err := strconv.ParseInt(cursor, 10, 64); err == nil {
            cursorTS = ts
        }
    }

    ctx := r.Context()

    // ── STEP 1+2+3: Valkey Pipeline 1 ───────────────────────────────────────
    // Personal feed, celebrity pull, global trending — single round-trip
    personalIDs, err := cache.GetPersonalFeed(ctx, userID, cursorTS, limit)
    if err != nil || len(personalIDs) == 0 {
        // Cold start: feed key expired (> 7 days inactive)
        go db.ReconstructFeed(ctx, userID)
        // Serve global feed immediately while reconstruction runs
        personalIDs, _ = cache.GetGlobalFeed(ctx, cursorTS, limit)
    }

    celebIDs := cache.GetCelebFeedForUser(ctx, userID, cursorTS)  // pipeline, see §3.1
    globalIDs, _ := cache.GetGlobalFeed(ctx, cursorTS, 5)

    // ── STEP 4: Merge + deduplicate in-memory ────────────────────────────────
    merged := dedup(append(append(personalIDs, celebIDs...), globalIDs...))
    if len(merged) > limit {
        merged = merged[:limit]
    }

    // ── STEP 5: Valkey Pipeline 2 — Hydration ────────────────────────────────
    posts, misses := cache.HydratePosts(ctx, merged)

    // ── STEP 6: PostgreSQL fallback for cache misses ──────────────────────────
    if len(misses) > 0 {
        fetched := db.FetchPostMeta(ctx, misses)
        for _, p := range fetched {
            cache.SetPostMeta(ctx, p)  // warm cache, TTL 24h
            posts = append(posts, p)
        }
    }

    // ── STEP 7: Sort + cursor ─────────────────────────────────────────────────
    sort.Slice(posts, func(i, j int) bool {
        return posts[i].PublishedAt > posts[j].PublishedAt
    })

    var nextCursor string
    if len(posts) > 0 {
        last := posts[len(posts)-1]
        nextCursor = strconv.FormatInt(last.PublishedAt, 10) + ":" + last.PostID
    }

    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(map[string]interface{}{
        "posts":       posts,
        "next_cursor": nextCursor,
    })
}

func dedup(ids []string) []string {
    seen := make(map[string]bool, len(ids))
    out  := ids[:0]
    for _, id := range ids {
        if !seen[id] {
            seen[id] = true
            out = append(out, id)
        }
    }
    return out
}
```

---

### 3.1 Valkey Pipeline Functions

```go
// internal/cache/valkey.go
package cache

import (
    "context"
    "encoding/json"
    "fmt"
    "os"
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

// ── Pipeline 1a: personal feed ───────────────────────────────────────────────
func GetPersonalFeed(ctx context.Context, userID string, cursorTS int64, limit int) ([]string, error) {
    key := fmt.Sprintf("feed:%s", userID)
    // Refresh TTL on access
    pipe := rdb.Pipeline()
    zCmd := pipe.ZRevRangeByScore(ctx, key, &redis.ZRangeBy{
        Max:    strconv.FormatInt(cursorTS, 10),
        Min:    "-inf",
        Offset: 0,
        Count:  int64(limit),
    })
    pipe.Expire(ctx, key, 7*24*time.Hour)
    pipe.Exec(ctx)
    return zCmd.Result()
}

// ── Pipeline 1b: celebrity pull — one pipeline for ALL celebrities ────────────
func GetCelebFeedForUser(ctx context.Context, userID string, cursorTS int64) []string {
    // Fetch celebrity list from Valkey set user:{uid}:celeb_follows
    celebs, _ := rdb.SMembers(ctx, fmt.Sprintf("user:%s:celeb_follows", userID)).Result()
    if len(celebs) == 0 {
        return nil
    }

    pipe := rdb.Pipeline()
    cmds := make([]*redis.StringSliceCmd, len(celebs))
    for i, cid := range celebs {
        cmds[i] = pipe.ZRevRangeByScore(ctx,
            fmt.Sprintf("author:%s:posts", cid),
            &redis.ZRangeBy{
                Max:   strconv.FormatInt(cursorTS, 10),
                Min:   "-inf",
                Count: 5,
            },
        )
    }
    pipe.Exec(ctx)

    var ids []string
    for _, cmd := range cmds {
        res, _ := cmd.Result()
        ids = append(ids, res...)
    }
    return ids
}

// ── Global trending ───────────────────────────────────────────────────────────
func GetGlobalFeed(ctx context.Context, cursorTS int64, count int) ([]string, error) {
    return rdb.ZRevRangeByScore(ctx, "feed:global", &redis.ZRangeBy{
        Max:   strconv.FormatInt(cursorTS, 10),
        Min:   "-inf",
        Count: int64(count),
    }).Result()
}

// ── Pipeline 2: hydration ─────────────────────────────────────────────────────
type PostMeta struct {
    PostID      string `json:"post_id"`
    Title       string `json:"title"`
    Slug        string `json:"slug"`
    Excerpt     string `json:"excerpt"`
    AuthorID    string `json:"author_id"`
    AuthorName  string `json:"author_name"`
    Hashtags    string `json:"hashtags"`
    PublishedAt int64  `json:"published_at"`
}

func HydratePosts(ctx context.Context, ids []string) ([]PostMeta, []string) {
    pipe := rdb.Pipeline()
    cmds := make([]*redis.MapStringStringCmd, len(ids))
    for i, id := range ids {
        cmds[i] = pipe.HGetAll(ctx, fmt.Sprintf("post:%s:meta", id))
    }
    pipe.Exec(ctx)

    var posts  []PostMeta
    var misses []string
    for i, cmd := range cmds {
        m, _ := cmd.Result()
        if len(m) == 0 {
            misses = append(misses, ids[i])
            continue
        }
        ts, _ := strconv.ParseInt(m["published_at"], 10, 64)
        posts = append(posts, PostMeta{
            PostID:      ids[i],
            Title:       m["title"],
            Slug:        m["slug"],
            Excerpt:     m["excerpt"],
            AuthorID:    m["author_id"],
            AuthorName:  m["author_name"],
            Hashtags:    m["hashtags"],
            PublishedAt: ts,
        })
    }
    return posts, misses
}

func SetPostMeta(ctx context.Context, p PostMeta) {
    key := fmt.Sprintf("post:%s:meta", p.PostID)
    rdb.HSet(ctx, key,
        "title",       p.Title,
        "slug",        p.Slug,
        "excerpt",     p.Excerpt,
        "author_id",   p.AuthorID,
        "author_name", p.AuthorName,
        "hashtags",    p.Hashtags,
        "published_at", strconv.FormatInt(p.PublishedAt, 10),
    )
    rdb.Expire(ctx, key, 24*time.Hour)
}

// ── Feed key write helpers ─────────────────────────────────────────────────────
const feedCap = 800

func AddToFeed(ctx context.Context, userID, postID string, score float64) {
    key := fmt.Sprintf("feed:%s", userID)
    pipe := rdb.Pipeline()
    pipe.ZAdd(ctx, key, redis.Z{Score: score, Member: postID})
    pipe.ZRemRangeByRank(ctx, key, 0, -feedCap-1)  // trim oldest beyond 800
    pipe.Expire(ctx, key, 7*24*time.Hour)
    pipe.Exec(ctx)
}

func AddToAuthorPosts(ctx context.Context, authorID, postID string, score float64) {
    rdb.ZAdd(ctx, fmt.Sprintf("author:%s:posts", authorID), redis.Z{
        Score:  score,
        Member: postID,
    })
}

func IsCelebrity(ctx context.Context, authorID string) bool {
    val, err := rdb.Get(ctx, fmt.Sprintf("celeb_threshold:%s", authorID)).Result()
    return err == nil && val == "1"
}
```

---

## 4. PostgreSQL Fallback (cache miss + cold start)

```go
// internal/db/postgres.go
package db

import (
    "context"
    "strings"

    "github.com/jackc/pgx/v5/pgxpool"
    "feed-service/internal/cache"
)

var pool *pgxpool.Pool

func Init(dsn string) {
    var err error
    pool, err = pgxpool.New(context.Background(), dsn)
    if err != nil {
        panic(err)
    }
}

// FetchPostMeta — batched query for cache misses (section 7.3 step 6)
func FetchPostMeta(ctx context.Context, postIDs []string) []cache.PostMeta {
    rows, err := pool.Query(ctx, `
        SELECT p.id, p.title, p.slug, p.excerpt,
               u.id, u.display_name,
               COALESCE(array_agg(h.name) FILTER (WHERE h.name IS NOT NULL), '{}'),
               EXTRACT(EPOCH FROM p.published_at)::bigint * 1000
          FROM posts p
          JOIN users u ON u.id = p.author_id
          LEFT JOIN post_hashtags ph ON ph.post_id = p.id
          LEFT JOIN hashtags h ON h.id = ph.hashtag_id
         WHERE p.id = ANY($1) AND p.status = 'published'
         GROUP BY p.id, u.id`,
        postIDs,
    )
    if err != nil {
        return nil
    }
    defer rows.Close()

    var out []cache.PostMeta
    for rows.Next() {
        var (
            p        cache.PostMeta
            hashtags []string
        )
        rows.Scan(&p.PostID, &p.Title, &p.Slug, &p.Excerpt,
            &p.AuthorID, &p.AuthorName, &hashtags, &p.PublishedAt)
        p.Hashtags = strings.Join(hashtags, ",")
        out = append(out, p)
    }
    return out
}

// ReconstructFeed — cold start for inactive users (section 7.9)
// Called async (goroutine) so current request returns global feed immediately
func ReconstructFeed(ctx context.Context, userID string) {
    // Fetch all followed author IDs
    rows, err := pool.Query(ctx,
        `SELECT followee_id FROM follows WHERE follower_id = $1`, userID)
    if err != nil {
        return
    }
    defer rows.Close()

    var authorIDs []string
    for rows.Next() {
        var id string
        rows.Scan(&id)
        authorIDs = append(authorIDs, id)
    }
    if len(authorIDs) == 0 {
        return
    }

    // Fetch last 200 posts per regular author (non-celebrity) from last 7 days
    postRows, err := pool.Query(ctx, `
        SELECT id, EXTRACT(EPOCH FROM published_at)::bigint * 1000
          FROM posts
         WHERE author_id = ANY($1)
           AND status = 'published'
           AND published_at > now() - interval '7 days'
         ORDER BY published_at DESC
         LIMIT 200`,
        authorIDs,
    )
    if err != nil {
        return
    }
    defer postRows.Close()

    for postRows.Next() {
        var postID string
        var score float64
        postRows.Scan(&postID, &score)
        cache.AddToFeed(ctx, userID, postID, score)
    }
}
```

---

## 5. Kafka Consumer — `post.published` Fan-out

```go
// internal/kafka/consumer_published.go
package kafka

import (
    "context"
    "encoding/json"
    "log"
    "os"

    "github.com/twmb/franz-go/pkg/kgo"
    "feed-service/internal/cache"
    "feed-service/internal/db"
)

type PostEvent struct {
    PostID      string   `json:"post_id"`
    AuthorID    string   `json:"author_id"`
    Title       string   `json:"title"`
    Slug        string   `json:"slug"`
    Excerpt     string   `json:"excerpt"`
    Hashtags    []string `json:"hashtags"`
    PublishedAtMs int64  `json:"published_at_ms"`
}

func RunPublishedConsumer(ctx context.Context) {
    cl, _ := kgo.NewClient(
        kgo.SeedBrokers(os.Getenv("KAFKA_BROKERS")),
        kgo.ConsumerGroup("feed-published-workers"),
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
            score := float64(evt.PublishedAtMs)

            // Is celebrity? If yes → only update author:{id}:posts (pull-side)
            if cache.IsCelebrity(ctx, evt.AuthorID) {
                cache.AddToAuthorPosts(ctx, evt.AuthorID, evt.PostID, score)
                // Also warm post meta
                warmPostMeta(ctx, evt)
                return
            }

            // Regular author: fan-out to each follower's feed sorted set
            followerIDs := db.GetFollowerIDs(ctx, evt.AuthorID)
            for _, uid := range followerIDs {
                cache.AddToFeed(ctx, uid, evt.PostID, score)
            }
            warmPostMeta(ctx, evt)
        })
        cl.AllowRebalance()
    }
}

func warmPostMeta(ctx context.Context, evt PostEvent) {
    import "strings"
    cache.SetPostMeta(ctx, cache.PostMeta{
        PostID:      evt.PostID,
        Title:       evt.Title,
        Slug:        evt.Slug,
        Excerpt:     evt.Excerpt,
        AuthorID:    evt.AuthorID,
        Hashtags:    strings.Join(evt.Hashtags, ","),
        PublishedAt: evt.PublishedAtMs,
    })
}
```

```go
// internal/db/postgres.go (additional)
func GetFollowerIDs(ctx context.Context, authorID string) []string {
    rows, _ := pool.Query(ctx,
        `SELECT follower_id FROM follows WHERE followee_id = $1`, authorID)
    defer rows.Close()
    var ids []string
    for rows.Next() {
        var id string
        rows.Scan(&id)
        ids = append(ids, id)
    }
    return ids
}
```

---

## 6. Kafka Consumer — `feed.invalidate` (Celebrity Posts)

```go
// internal/kafka/consumer_invalidate.go
package kafka

import (
    "context"
    "encoding/json"
    "os"

    "github.com/twmb/franz-go/pkg/kgo"
    "feed-service/internal/cache"
)

func RunInvalidateConsumer(ctx context.Context) {
    cl, _ := kgo.NewClient(
        kgo.SeedBrokers(os.Getenv("KAFKA_BROKERS")),
        kgo.ConsumerGroup("feed-invalidate-workers"),
        kgo.ConsumeTopics("feed.invalidate"),
    )
    defer cl.Close()

    for {
        fetches := cl.PollFetches(ctx)
        fetches.EachRecord(func(rec *kgo.Record) {
            var evt PostEvent
            if err := json.Unmarshal(rec.Value, &evt); err != nil {
                return
            }
            // Update celebrity's author:{id}:posts sorted set
            cache.AddToAuthorPosts(ctx, evt.AuthorID, evt.PostID, float64(evt.PublishedAtMs))
            warmPostMeta(ctx, evt)
        })
        cl.AllowRebalance()
    }
}
```

---

## 7. Celebrity Threshold Check

`celeb_threshold:{author_id}` is a string key in Valkey:
- Value `"1"` → celebrity (> 10,000 followers) → fan-out on **read**
- Missing / `"0"` → regular author → fan-out on **write**

The key is set by a background **CronJob** (every 15 min) that queries:
```sql
SELECT id FROM users WHERE follower_count > 10000;
```
Then for each:
```bash
valkey-cli SET celeb_threshold:{id} "1" EX 86400
```

The Feed Service reads it via `cache.IsCelebrity()` — no DB hit on the hot path.

---

## 8. Feed Key Cap + TTL

Handled inside `cache.AddToFeed`:
```
ZADD  feed:{uid}  {score}  {post_id}
ZREMRANGEBYRANK  feed:{uid}  0  -801    ← trim beyond 800
EXPIRE  feed:{uid}  604800              ← 7 days, refreshed on every ZADD and GET
```

---

## 9. Kubernetes Manifests

### Deployment

```yaml
# k8s/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: feed-service
  namespace: platform
spec:
  replicas: 3   # matches KEDA minReplicaCount
  selector:
    matchLabels:
      app: feed-service
  template:
    metadata:
      labels:
        app: feed-service
      annotations:
        sidecar.istio.io/inject: "true"
    spec:
      topologySpreadConstraints:
      - maxSkew: 1
        topologyKey: kubernetes.io/hostname
        whenUnsatisfiable: DoNotSchedule
        labelSelector:
          matchLabels:
            app: feed-service
      containers:
      - name: feed-service
        image: ghcr.io/your-org/feed-service:latest
        ports:
        - containerPort: 8080
        env:
        - name: VALKEY_ADDR
          value: valkey.valkey.svc.cluster.local:6379
        - name: VALKEY_PASSWORD
          value: Valkey@2025!
        - name: DATABASE_RO_URL
          value: postgres://platform_user:Platform@2025!@postgres-ha-ro.platform.svc.cluster.local:5432/platform
        - name: KAFKA_BROKERS
          value: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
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
            cpu: 200m
            memory: 256Mi
          limits:
            cpu: 1000m
            memory: 512Mi
---
apiVersion: v1
kind: Service
metadata:
  name: feed-service
  namespace: platform
spec:
  selector:
    app: feed-service
  ports:
  - port: 80
    targetPort: 8080
```

### PodDisruptionBudget

```yaml
# k8s/pdb.yaml
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: feed-service-pdb
  namespace: platform
spec:
  maxUnavailable: 1
  selector:
    matchLabels:
      app: feed-service
```

### KEDA ScaledObject

```yaml
# k8s/keda-scaledobject.yaml
apiVersion: keda.sh/v1alpha1
kind: ScaledObject
metadata:
  name: feed-service-scaler
  namespace: platform
spec:
  scaleTargetRef:
    name: feed-service
  minReplicaCount: 3
  maxReplicaCount: 50
  cooldownPeriod: 300      # 5-min cooldown prevents oscillation
  triggers:
  # Primary trigger: Prometheus queue depth
  - type: prometheus
    metadata:
      serverAddress: http://prom-stack-kube-prometheus-prometheus.monitoring.svc.cluster.local:9090
      metricName: feed_requests_pending
      threshold: "100"     # 1 replica per 100 queued feed requests
      query: feed_requests_pending
  # Secondary trigger: celebrity post backlog
  - type: kafka
    metadata:
      bootstrapServers: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
      consumerGroup: feed-invalidate-workers
      topic: feed.invalidate
      lagThreshold: "20"
```

---

## 10. Latency Budget (section 7.8)

| Stage | Latency |
|---|---|
| Valkey pipeline 1 (feed + celeb + global) | 3–8 ms |
| In-memory merge + dedup | < 1 ms |
| Valkey pipeline 2 (hydration × 20) | 2–5 ms |
| **P99 cache-hit total** | **< 25 ms** |
| PostgreSQL fallback (cache miss) | 20–80 ms |

---

## 11. Failure Handling Summary

| Failure | Behaviour |
|---|---|
| Feed pod crash | Kong drops pod (readiness probe). Min 3 replicas absorb load. k3s reschedules in 5–15s. |
| Worker node down | Topology spread prevents concentration. Valkey replica elected in ~5s. |
| Valkey shard unavailable | Istio circuit-breaker opens on >5% errors/10s. Feed switches affected shard to PG fallback. P99 rises to ~80ms, no errors. |
| PG read replica down | pgBouncer failover to primary. Cold-start feeds slower; cache-hit reads unaffected. |
| Traffic spike | KEDA adds replicas in 15–30s. 3 min pods sustain 6–15k req/s before scale-out. |

---

## Quick Reference

| Valkey Key | Operation | When |
|---|---|---|
| `feed:{uid}` | `ZREVRANGEBYSCORE` | GET /feed pipeline 1 |
| `author:{aid}:posts` | `ZREVRANGEBYSCORE` | celebrity pull, pipeline 1 |
| `feed:global` | `ZREVRANGEBYSCORE` | trending injection, pipeline 1 |
| `post:{pid}:meta` | `HGETALL` | hydration, pipeline 2 |
| `celeb_threshold:{aid}` | `GET` | fan-out decision on publish |
| `user:{uid}:celeb_follows` | `SMEMBERS` | which celebrities to pull |
| `cursor:{uid}:{session}` | `SET` / `GET` | optional session state (2h TTL) |
