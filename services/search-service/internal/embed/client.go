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

	"search-service/internal/cache"
)

const embedPath = "/embed"

// Client is the interface for obtaining 384-dim embedding vectors.
// Implemented by httpClient (real) and mockClient (test).
type Client interface {
	GetEmbedding(ctx context.Context, query string) ([]float32, error)
}

type embedReq struct {
	Text string `json:"text"`
}

type embedResp struct {
	Embedding []float32 `json:"embedding"`
}

// httpClient polls Valkey every 30s for the Colab ngrok URL and POSTs to it.
type httpClient struct {
	cache      cache.Store
	mu         sync.RWMutex
	currentURL string
	httpCl     *http.Client
}

// New creates an embedding client backed by Valkey endpoint discovery.
// Starts a background goroutine to refresh the endpoint URL every 30s.
func New(c cache.Store) Client {
	ec := &httpClient{
		cache:  c,
		httpCl: &http.Client{Timeout: 5 * time.Second},
	}
	ec.refresh() // initial load
	go ec.pollEndpoint()
	return ec
}

// pollEndpoint refreshes the ngrok URL from Valkey every 30s.
func (c *httpClient) pollEndpoint() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		c.refresh()
	}
}

func (c *httpClient) refresh() {
	url, err := c.cache.GetEndpoint(context.Background())
	if err == nil && url != "" {
		c.mu.Lock()
		c.currentURL = url
		c.mu.Unlock()
	}
}

// GetEmbedding returns a 384-dim float32 vector for the query.
// Cache lookup: GET embed:{md5(query)} → on miss, POST to Colab endpoint.
func (c *httpClient) GetEmbedding(ctx context.Context, query string) ([]float32, error) {
	cacheKey := fmt.Sprintf("embed:%x", md5.Sum([]byte(query)))

	// Cache hit path
	if vec, err := c.cache.GetCachedVector(ctx, cacheKey); err == nil {
		return vec, nil
	}

	// Get current ngrok URL
	c.mu.RLock()
	baseURL := c.currentURL
	c.mu.RUnlock()

	if baseURL == "" {
		return nil, fmt.Errorf("embed:endpoint:current not set in Valkey")
	}

	// POST to Colab embedding server
	body, err := json.Marshal(embedReq{Text: query})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+embedPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpCl.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embedding service unreachable: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embedding service returned %d", resp.StatusCode)
	}

	var result embedResp
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(result.Embedding) == 0 {
		return nil, fmt.Errorf("empty embedding returned")
	}

	// Cache the result asynchronously — don't block the request
	go c.cache.SetCachedVector(context.Background(), cacheKey, result.Embedding) //nolint:errcheck

	return result.Embedding, nil
}
