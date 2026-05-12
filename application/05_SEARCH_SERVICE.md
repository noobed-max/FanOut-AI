# 05 — Search Service Build Guide

> **Language**: Go · **Router**: Chi · **Vector DB**: Milvus · **FTS**: OpenSearch · **Embed**: Colab HTTP (ngrok, URL from Valkey) · **Cache**: Valkey

> **Note on Embedding**: The Embedding Service runs on Colab (not in-cluster). Its ngrok URL is stored in `embed:endpoint:current` in Valkey. The Search Service reads this key at startup and re-polls every 30s. HTTP POST instead of gRPC — same interface, zero code changes when the URL rotates.

---

## 1. Project Structure

```
search-service/
├── cmd/main.go
├── internal/
│   ├── config/       config.go
│   ├── cache/        valkey.go          (embed cache + endpoint polling)
│   ├── embed/        client.go          (HTTP POST to Colab ngrok URL)
│   ├── milvus/       client.go          (ANN search)
│   ├── opensearch/   client.go          (BM25 search)
│   ├── rerank/       reranker.go        (linear score combiner)
│   └── handler/
│       ├── search.go
│       └── health.go
├── Dockerfile
├── go.mod
└── k8s/
    ├── deployment.yaml
    ├── service.yaml
    └── keda-scaledobject.yaml
```

### Key dependencies

```
github.com/go-chi/chi/v5
github.com/redis/go-redis/v9
github.com/milvus-io/milvus-sdk-go/v2
github.com/opensearch-project/opensearch-go/v2
```

---

## 2. Embedding Client (Colab HTTP)

```go
// internal/embed/client.go
package embed

import (
    "bytes"
    "context"
    "crypto/md5"
    "encoding/json"
    "fmt"
    "net/http"
    "sync"
    "time"

    "github.com/redis/go-redis/v9"
)

var (
    mu          sync.RWMutex
    endpointURL string
    httpClient  = &http.Client{Timeout: 5 * time.Second}
    rdb         *redis.Client
)

func Init(r *redis.Client) {
    rdb = r
    refresh()
    go func() {
        for range time.Tick(30 * time.Second) {
            refresh()
        }
    }()
}

func refresh() {
    url, err := rdb.Get(context.Background(), "embed:endpoint:current").Result()
    if err == nil && url != "" {
        mu.Lock()
        endpointURL = url
        mu.Unlock()
    }
}

type embedReq struct {
    Text string `json:"text"`
}

type embedResp struct {
    Embedding []float32 `json:"embedding"`
}

// GetEmbedding returns a 384-dim vector for the query.
// Checks Valkey cache first; on miss, calls the Colab ngrok endpoint.
func GetEmbedding(ctx context.Context, query string) ([]float32, error) {
    cacheKey := fmt.Sprintf("embed:%x", md5.Sum([]byte(query)))

    // Cache hit
    if cached, err := rdb.Get(ctx, cacheKey).Bytes(); err == nil {
        var vec []float32
        if json.Unmarshal(cached, &vec) == nil {
            return vec, nil
        }
    }

    mu.RLock()
    url := endpointURL + "/embed"
    mu.RUnlock()

    if url == "/embed" {
        return nil, fmt.Errorf("embed:endpoint:current not set in Valkey")
    }

    body, _ := json.Marshal(embedReq{Text: query})
    req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
    req.Header.Set("Content-Type", "application/json")

    resp, err := httpClient.Do(req)
    if err != nil {
        return nil, fmt.Errorf("embedding service unreachable: %w", err)
    }
    defer resp.Body.Close()

    var result embedResp
    if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
        return nil, err
    }

    // Cache for 1 hour
    if b, err := json.Marshal(result.Embedding); err == nil {
        rdb.Set(ctx, cacheKey, b, time.Hour)
    }

    return result.Embedding, nil
}
```

---

## 3. Milvus Collection Schema + ANN Search

### 3.1 Collection Setup (run once)

```go
// internal/milvus/client.go
package milvus

import (
    "context"
    "os"

    "github.com/milvus-io/milvus-sdk-go/v2/client"
    "github.com/milvus-io/milvus-sdk-go/v2/entity"
)

const Collection = "posts"

var Client client.Client

func Init() error {
    var err error
    Client, err = client.NewClient(context.Background(), client.Config{
        Address: os.Getenv("MILVUS_ADDR"), // milvus.milvus.svc.cluster.local:19530
    })
    return err
}

// CreateCollection — run once at platform setup
func CreateCollection(ctx context.Context) error {
    schema := &entity.Schema{
        CollectionName: Collection,
        Fields: []*entity.Field{
            {Name: "post_id",     DataType: entity.FieldTypeVarChar, PrimaryKey: true, AutoID: false,
             TypeParams: map[string]string{"max_length": "36"}},
            {Name: "author_id",  DataType: entity.FieldTypeVarChar,
             TypeParams: map[string]string{"max_length": "36"}},
            {Name: "hashtag_ids",DataType: entity.FieldTypeArray,   ElementType: entity.FieldTypeInt32,
             TypeParams: map[string]string{"max_capacity": "20"}},
            {Name: "published_at",DataType: entity.FieldTypeInt64},  // unix ms
            {Name: "embedding",  DataType: entity.FieldTypeFloatVector,
             TypeParams: map[string]string{"dim": "384"}},
        },
    }

    if err := Client.CreateCollection(ctx, schema, 1); err != nil {
        return err
    }

    // HNSW index on embedding field
    idx, _ := entity.NewIndexHNSW(entity.L2, 8, 64)
    return Client.CreateIndex(ctx, Collection, "embedding", idx, false)
}
```

### 3.2 ANN Search

```go
type MilvusHit struct {
    PostID string
    Score  float32
}

func ANNSearch(ctx context.Context, vec []float32, topK int) ([]MilvusHit, error) {
    sp, _ := entity.NewIndexHNSWSearchParam(16) // ef=16

    results, err := Client.Search(ctx, Collection, nil, "",
        []string{"post_id"},
        []entity.Vector{entity.FloatVector(vec)},
        "embedding",
        entity.L2,
        topK,
        sp,
    )
    if err != nil {
        return nil, err
    }

    var hits []MilvusHit
    for _, res := range results {
        idCol := res.Fields.GetColumn("post_id")
        for i := 0; i < res.ResultCount; i++ {
            id, _ := idCol.GetAsString(i)
            hits = append(hits, MilvusHit{PostID: id, Score: res.Scores[i]})
        }
    }
    return hits, nil
}
```

---

## 4. OpenSearch BM25 Query

```go
// internal/opensearch/client.go
package opensearch

import (
    "bytes"
    "context"
    "encoding/json"
    "os"

    "github.com/opensearch-project/opensearch-go/v2"
    "github.com/opensearch-project/opensearch-go/v2/opensearchapi"
)

var Client *opensearch.Client

func Init() error {
    var err error
    Client, err = opensearch.NewClient(opensearch.Config{
        Addresses: []string{os.Getenv("OPENSEARCH_ADDR")},
        Username:  "admin",
        Password:  os.Getenv("OPENSEARCH_PASSWORD"),
        Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
    })
    return err
}

type OSHit struct {
    PostID string
    Score  float64
}

func BM25Search(ctx context.Context, query, hashtag, author string, topK int) ([]OSHit, error) {
    // Build query DSL
    must := []map[string]interface{}{
        {"multi_match": map[string]interface{}{
            "query":  query,
            "fields": []string{"title^2", "content_text", "excerpt", "hashtags"},
            "type":   "best_fields",
        }},
    }

    filter := []map[string]interface{}{
        {"term": map[string]interface{}{"status": "published"}},
    }
    if hashtag != "" {
        filter = append(filter, map[string]interface{}{
            "term": map[string]interface{}{"hashtags.keyword": hashtag},
        })
    }
    if author != "" {
        filter = append(filter, map[string]interface{}{
            "term": map[string]interface{}{"author_username": author},
        })
    }

    dsl := map[string]interface{}{
        "size": topK,
        "query": map[string]interface{}{
            "function_score": map[string]interface{}{
                "query": map[string]interface{}{
                    "bool": map[string]interface{}{
                        "must":   must,
                        "filter": filter,
                    },
                },
                // Recency decay: posts older than 30 days score lower
                "functions": []map[string]interface{}{{
                    "gauss": map[string]interface{}{
                        "published_at": map[string]interface{}{
                            "origin": "now",
                            "scale":  "30d",
                            "decay":  0.5,
                        },
                    },
                }},
                "boost_mode": "multiply",
            },
        },
    }

    body, _ := json.Marshal(dsl)
    req := opensearchapi.SearchRequest{
        Index: []string{"posts"},
        Body:  bytes.NewReader(body),
    }
    res, err := req.Do(ctx, Client)
    if err != nil {
        return nil, err
    }
    defer res.Body.Close()

    var result struct {
        Hits struct {
            Hits []struct {
                ID    string  `json:"_id"`
                Score float64 `json:"_score"`
            } `json:"hits"`
        } `json:"hits"`
    }
    json.NewDecoder(res.Body).Decode(&result)

    var hits []OSHit
    for _, h := range result.Hits.Hits {
        hits = append(hits, OSHit{PostID: h.ID, Score: h.Score})
    }
    return hits, nil
}
```

---

## 5. Linear Reranker

```go
// internal/rerank/reranker.go
package rerank

import "sort"

type Result struct {
    PostID      string
    FinalScore  float64
}

// Combine normalises both score lists to [0,1] then linearly weights:
//   final = 0.6 * semantic_score + 0.4 * bm25_score
// (semantic weighted higher for natural-language queries)
func Combine(
    annHits  []struct{ PostID string; Score float32 },
    bm25Hits []struct{ PostID string; Score float64 },
    topK int,
) []Result {

    // Normalise ANN (L2 distance → similarity: lower is better, invert)
    maxANN := float32(1)
    for _, h := range annHits {
        if h.Score > maxANN { maxANN = h.Score }
    }
    annScores := make(map[string]float64, len(annHits))
    for _, h := range annHits {
        annScores[h.PostID] = float64(1 - h.Score/maxANN)
    }

    // Normalise BM25
    maxBM25 := 1.0
    for _, h := range bm25Hits {
        if h.Score > maxBM25 { maxBM25 = h.Score }
    }
    bm25Scores := make(map[string]float64, len(bm25Hits))
    for _, h := range bm25Hits {
        bm25Scores[h.PostID] = h.Score / maxBM25
    }

    // Union of all post IDs
    seen := make(map[string]bool)
    var allIDs []string
    for _, h := range annHits  { if !seen[h.PostID] { seen[h.PostID]=true; allIDs=append(allIDs,h.PostID) } }
    for _, h := range bm25Hits { if !seen[h.PostID] { seen[h.PostID]=true; allIDs=append(allIDs,h.PostID) } }

    results := make([]Result, 0, len(allIDs))
    for _, id := range allIDs {
        final := 0.6*annScores[id] + 0.4*bm25Scores[id]
        results = append(results, Result{PostID: id, FinalScore: final})
    }

    sort.Slice(results, func(i, j int) bool {
        return results[i].FinalScore > results[j].FinalScore
    })
    if len(results) > topK {
        results = results[:topK]
    }
    return results
}
```

---

## 6. Search Handler — Full Flow

```go
// handler/search.go
package handler

import (
    "context"
    "encoding/json"
    "net/http"
    "strconv"
    "sync"

    "search-service/internal/cache"
    "search-service/internal/embed"
    "search-service/internal/milvus"
    "search-service/internal/opensearch"
    "search-service/internal/rerank"
)

func Search(w http.ResponseWriter, r *http.Request) {
    q       := r.URL.Query().Get("q")
    hashtag := r.URL.Query().Get("hashtag")
    author  := r.URL.Query().Get("author")
    topK    := 20
    if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
        topK = n
    }

    ctx := r.Context()

    // Step 1 — get embedding (Valkey cache → Colab HTTP)
    vec, err := embed.GetEmbedding(ctx, q)
    if err != nil {
        http.Error(w, "embedding service unavailable", 503)
        return
    }

    // Step 2 — parallel ANN (Milvus) + BM25 (OpenSearch)
    var (
        wg       sync.WaitGroup
        annHits  []milvus.MilvusHit
        bm25Hits []opensearch.OSHit
        annErr, bm25Err error
    )

    wg.Add(2)
    go func() {
        defer wg.Done()
        annHits, annErr = milvus.ANNSearch(ctx, vec, topK*2)
    }()
    go func() {
        defer wg.Done()
        bm25Hits, bm25Err = opensearch.BM25Search(ctx, q, hashtag, author, topK*2)
    }()
    wg.Wait()

    if annErr != nil && bm25Err != nil {
        http.Error(w, "search backends unavailable", 503)
        return
    }

    // Step 3 — rerank
    type annH  = struct{ PostID string; Score float32  }
    type bm25H = struct{ PostID string; Score float64 }
    annIn  := make([]annH,  len(annHits))
    bm25In := make([]bm25H, len(bm25Hits))
    for i, h := range annHits  { annIn[i]  = annH{h.PostID,  h.Score} }
    for i, h := range bm25Hits { bm25In[i] = bm25H{h.PostID, h.Score} }

    ranked := rerank.Combine(annIn, bm25In, topK)

    // Step 4 — hydrate from Valkey post meta (same helper as feed service)
    ids := make([]string, len(ranked))
    for i, r := range ranked { ids[i] = r.PostID }

    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(map[string]interface{}{
        "results": ranked,
        "post_ids": ids,
    })
}
```

---

## 7. `cmd/main.go`

```go
package main

import (
    "log"
    "net/http"
    "os"

    "github.com/go-chi/chi/v5"
    "github.com/go-chi/chi/v5/middleware"
    "github.com/redis/go-redis/v9"

    "search-service/internal/embed"
    "search-service/internal/handler"
    milvusclient "search-service/internal/milvus"
    osclient "search-service/internal/opensearch"
)

func main() {
    rdb := redis.NewClient(&redis.Options{
        Addr:     os.Getenv("VALKEY_ADDR"),
        Password: os.Getenv("VALKEY_PASSWORD"),
    })

    embed.Init(rdb)
    milvusclient.Init()
    osclient.Init()

    r := chi.NewRouter()
    r.Use(middleware.Logger, middleware.Recoverer)
    r.Get("/healthz/ready", handler.Healthz)
    r.Get("/search", handler.Search)

    log.Println("search-service :8080")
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
  name: search-service
  namespace: platform
spec:
  replicas: 2
  selector:
    matchLabels:
      app: search-service
  template:
    metadata:
      labels:
        app: search-service
      annotations:
        sidecar.istio.io/inject: "true"
    spec:
      containers:
      - name: search-service
        image: ghcr.io/your-org/search-service:latest
        ports:
        - containerPort: 8080
        env:
        - name: VALKEY_ADDR
          value: valkey.valkey.svc.cluster.local:6379
        - name: VALKEY_PASSWORD
          value: Valkey@2025!
        - name: MILVUS_ADDR
          value: milvus.milvus.svc.cluster.local:19530
        - name: OPENSEARCH_ADDR
          value: https://opensearch-cluster-master.opensearch.svc.cluster.local:9200
        - name: OPENSEARCH_PASSWORD
          value: OpenSearch@2025!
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
  name: search-service
  namespace: platform
spec:
  selector:
    app: search-service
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
  name: search-service-scaler
  namespace: platform
spec:
  scaleTargetRef:
    name: search-service
  minReplicaCount: 2
  maxReplicaCount: 20
  triggers:
  - type: kafka
    metadata:
      bootstrapServers: platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092
      consumerGroup: embed-requested-workers
      topic: embed.requested
      lagThreshold: "10"
```

---

## 9. Milvus Collection Setup (one-time)

```bash
# Run as a Kubernetes Job once at platform setup
kubectl run milvus-setup --rm -it --image=golang:1.22 \
  --env MILVUS_ADDR=milvus.milvus.svc.cluster.local:19530 \
  -- /bin/sh -c "go run /setup/create_collection.go"
```

Or call `milvus.CreateCollection()` from an init Job that runs before the service deployment.

---

## Quick Reference

| Endpoint | Method | Notes |
|---|---|---|
| `/search?q=&hashtag=&author=` | GET | parallel ANN + BM25, reranked |
| `/healthz/ready` | GET | readiness / liveness |

**Score weights**: `0.6 × semantic (ANN)` + `0.4 × keyword (BM25)`

**Embedding flow**:
```
query → Valkey cache check (embed:{md5(q)}, 1h TTL)
      → miss: POST embed:endpoint:current/embed
      → cache write
      → float32[384] vector
```

**Valkey keys used**:
| Key | Purpose |
|---|---|
| `embed:endpoint:current` | Colab ngrok URL, polled every 30s |
| `embed:{md5(query)}` | Cached vector, TTL 1h |
