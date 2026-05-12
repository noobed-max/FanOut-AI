package embed

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"embedding-client/internal/cache"
)

const (
	embeddingDim = 384
	embedPath    = "/embed"
	pollInterval = 30 * time.Second
	httpTimeout  = 8 * time.Second
)

// Client is the interface for obtaining text embedding vectors.
type Client interface {
	Embed(ctx context.Context, text string) ([]float32, error)
	CurrentEndpoint() string
}

// embedClient is the concrete implementation.
// cacheVecFn is swappable so tests can assert on synchronous cache writes.
type embedClient struct {
	cache      cache.Store
	mu         sync.RWMutex
	currentURL string
	httpCl     *http.Client
	cacheVecFn func(key string, vec []float32) // production: async goroutine; tests: sync
}

// New creates a production embedding client.
// Immediately fetches the Colab endpoint from Valkey, then polls every 30s.
func New(c cache.Store) Client {
	ec := &embedClient{
		cache:  c,
		httpCl: &http.Client{Timeout: httpTimeout},
	}
	ec.cacheVecFn = func(key string, vec []float32) {
		go ec.writeCacheAsync(key, vec)
	}
	ec.refresh()
	go ec.pollLoop()
	return ec
}

func (c *embedClient) pollLoop() {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for range ticker.C {
		c.refresh()
	}
}

func (c *embedClient) refresh() {
	url, err := c.cache.GetEndpoint(context.Background())
	if err != nil {
		log.Printf("[embed] endpoint poll failed: %v (TF-IDF fallback active)", err)
		return
	}
	c.mu.Lock()
	c.currentURL = url
	c.mu.Unlock()
	log.Printf("[embed] endpoint refreshed: %s", url)
}

func (c *embedClient) CurrentEndpoint() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.currentURL
}

// Embed returns a 384-dim L2-normalised float32 vector for text.
//
// Priority:
//  1. Valkey cache (embed:{md5(text)}) — sub-millisecond
//  2. Colab HTTP POST /embed — GPU E5-large-v2 (intfloat/e5-large-v2, dim=384)
//  3. TF-IDF hash fallback — sparse, keeps Milvus writes flowing when Colab is down
func (c *embedClient) Embed(ctx context.Context, text string) ([]float32, error) {
	cacheKey := fmt.Sprintf("embed:%x", md5.Sum([]byte(text)))

	// ── 1. Cache hit ──────────────────────────────────────────────────────────
	if vec, err := c.cache.GetCachedVector(ctx, cacheKey); err == nil && len(vec) > 0 {
		return vec, nil
	}

	// ── 2. Colab HTTP ─────────────────────────────────────────────────────────
	c.mu.RLock()
	baseURL := c.currentURL
	c.mu.RUnlock()

	if baseURL != "" {
		if vec, err := c.callColab(ctx, baseURL+embedPath, text); err == nil {
			c.cacheVecFn(cacheKey, vec)
			return vec, nil
		} else {
			log.Printf("[embed] Colab failed (%s): %v — falling back to TF-IDF", baseURL, err)
		}
	} else {
		log.Printf("[embed] no endpoint registered — TF-IDF fallback for %q", shorten(text))
	}

	// ── 3. TF-IDF fallback ────────────────────────────────────────────────────
	// Sparse 384-dim hash projection — non-semantic but keeps Milvus current.
	// NOT cached — next successful Colab call will replace it on re-embed.
	log.Printf("[embed] TF-IDF fallback active for %q", shorten(text))
	return tfidfFallback(text), nil
}

func (c *embedClient) callColab(ctx context.Context, url, text string) ([]float32, error) {
	body, err := json.Marshal(map[string]string{
		"text":   text,
		"prefix": "passage", // E5: "passage:" for indexing, "query:" for search
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpCl.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Colab returned %d", resp.StatusCode)
	}

	var result struct {
		Embedding []float32 `json:"embedding"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if len(result.Embedding) == 0 {
		return nil, fmt.Errorf("empty embedding")
	}
	return result.Embedding, nil
}

func (c *embedClient) writeCacheAsync(key string, vec []float32) {
	if err := c.cache.SetCachedVector(context.Background(), key, vec); err != nil {
		log.Printf("[embed] cache write failed %s: %v", key, err)
	}
}

// tfidfFallback — FNV32 hash projection into 384 bins, L2 normalised.
func tfidfFallback(text string) []float32 {
	vec := make([]float32, embeddingDim)
	for _, word := range strings.Fields(strings.ToLower(text)) {
		idx := fnv32(word) % uint32(embeddingDim)
		vec[idx] += 1.0
	}
	var norm float64
	for _, v := range vec {
		norm += float64(v) * float64(v)
	}
	norm = math.Sqrt(norm)
	if norm > 0 {
		for i := range vec {
			vec[i] = float32(float64(vec[i]) / norm)
		}
	}
	return vec
}

func fnv32(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

func shorten(s string) string {
	if len(s) > 60 {
		return s[:60] + "..."
	}
	return s
}
