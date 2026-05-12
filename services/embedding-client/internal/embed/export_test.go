package embed

import (
	"context"
	"net/http"
	"time"

	"embedding-client/internal/cache"
)

// NewForTest creates a test-only embedClient:
//   - No background polling goroutine
//   - Synchronous cache writes (for reliable test assertions)
//   - 5s HTTP timeout for fast test failures
//
// The current endpoint is set synchronously from cache on creation.
func NewForTest(c cache.Store) *embedClient {
	ec := &embedClient{
		cache: c,
		httpCl: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
	// Synchronous cache write: tests can assert cache was populated immediately
	ec.cacheVecFn = func(key string, vec []float32) {
		c.SetCachedVector(context.Background(), key, vec) //nolint:errcheck
	}
	// Load endpoint synchronously (no goroutine)
	url, err := c.GetEndpoint(context.Background())
	if err == nil && url != "" {
		ec.currentURL = url
	}
	return ec
}
