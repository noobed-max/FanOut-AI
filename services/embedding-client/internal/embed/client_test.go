package embed_test

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"embedding-client/internal/embed"
)

// ─── Mock cache ───────────────────────────────────────────────────────────────

type mockCache struct {
	endpoint   string
	vectors    map[string][]float32
	endpointErr error
}

func newMockCache(endpoint string) *mockCache {
	return &mockCache{endpoint: endpoint, vectors: make(map[string][]float32)}
}

func (m *mockCache) GetEndpoint(_ context.Context) (string, error) {
	if m.endpointErr != nil {
		return "", m.endpointErr
	}
	return m.endpoint, nil
}

func (m *mockCache) GetCachedVector(_ context.Context, key string) ([]float32, error) {
	if v, ok := m.vectors[key]; ok {
		return v, nil
	}
	return nil, errors.New("miss")
}

func (m *mockCache) SetCachedVector(_ context.Context, key string, vec []float32) error {
	m.vectors[key] = vec
	return nil
}

func (m *mockCache) Ping(_ context.Context) error { return nil }

// ─── Helper ───────────────────────────────────────────────────────────────────

// testVec returns a fake 384-dim normalised float32 vector.
func testVec(seed float32) []float32 {
	vec := make([]float32, 384)
	for i := range vec {
		vec[i] = seed / float32(i+1)
	}
	return vec
}

// ─── embed.Client tests ───────────────────────────────────────────────────────

func TestEmbed_CacheHit(t *testing.T) {
	colabCalled := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		colabCalled = true
		json.NewEncoder(w).Encode(map[string]interface{}{"embedding": testVec(1.0)})
	}))
	defer ts.Close()

	mc := newMockCache(ts.URL)
	// Compute the cache key the same way client.go does
	cacheKey := fmt.Sprintf("embed:%x", md5.Sum([]byte("hello")))
	mc.vectors[cacheKey] = testVec(2.0)

	cl := embed.NewForTest(mc)
	vec, err := cl.Embed(context.Background(), "hello")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if colabCalled {
		t.Error("Colab should NOT be called on cache hit")
	}
	if len(vec) != 384 {
		t.Errorf("expected 384-dim vector, got %d", len(vec))
	}
}

func TestEmbed_ColabHit(t *testing.T) {
	expected := testVec(3.0)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"embedding": expected})
	}))
	defer ts.Close()

	mc := newMockCache(ts.URL)
	cl := embed.NewForTest(mc)

	vec, err := cl.Embed(context.Background(), "test query for colab")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(vec) != len(expected) {
		t.Errorf("expected %d-dim, got %d", len(expected), len(vec))
	}
}

func TestEmbed_TFIDFFallback_WhenNoEndpoint(t *testing.T) {
	mc := newMockCache("") // empty endpoint
	mc.endpointErr = errors.New("key not found")
	cl := embed.NewForTest(mc)

	vec, err := cl.Embed(context.Background(), "fallback test phrase")
	if err != nil {
		t.Fatalf("TF-IDF fallback should not return error, got: %v", err)
	}
	if len(vec) != 384 {
		t.Errorf("TF-IDF fallback must return 384-dim vector, got %d", len(vec))
	}
}

func TestEmbed_TFIDFFallback_WhenColabDown(t *testing.T) {
	// Endpoint set but server returns error
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "server error", http.StatusInternalServerError)
	}))
	defer ts.Close()

	mc := newMockCache(ts.URL)
	cl := embed.NewForTest(mc)

	vec, err := cl.Embed(context.Background(), "colab down test")
	if err != nil {
		t.Fatalf("should fall back to TF-IDF, not return error: %v", err)
	}
	if len(vec) != 384 {
		t.Errorf("fallback must be 384-dim, got %d", len(vec))
	}
}

func TestEmbed_TFIDF_IsL2Normalised(t *testing.T) {
	mc := newMockCache("")
	mc.endpointErr = errors.New("no endpoint")
	cl := embed.NewForTest(mc)

	vec, _ := cl.Embed(context.Background(), "go kafka milvus search platform embedding")
	var norm float64
	for _, v := range vec {
		norm += float64(v) * float64(v)
	}
	// sqrt(norm) should be ~1.0
	if norm < 0.99 || norm > 1.01 {
		t.Errorf("TF-IDF vector not L2 normalised: ||v||^2 = %.4f, want 1.0", norm)
	}
}

func TestEmbed_ColabPayloadHasPassagePrefix(t *testing.T) {
	var capturedBody map[string]string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&capturedBody)
		json.NewEncoder(w).Encode(map[string]interface{}{"embedding": testVec(1.0)})
	}))
	defer ts.Close()

	mc := newMockCache(ts.URL)
	cl := embed.NewForTest(mc)
	cl.Embed(context.Background(), "my blog post content")

	if capturedBody["prefix"] != "passage" {
		t.Errorf("expected prefix=passage for indexing, got %q", capturedBody["prefix"])
	}
	if capturedBody["text"] != "my blog post content" {
		t.Errorf("expected text to be passed through, got %q", capturedBody["text"])
	}
}

func TestEmbed_CachePopulatedAfterColabHit(t *testing.T) {
	expected := testVec(5.0)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]interface{}{"embedding": expected})
	}))
	defer ts.Close()

	mc := newMockCache(ts.URL)
	cl := embed.NewForTest(mc)

	// First call — hits Colab
	cl.Embed(context.Background(), "cache population test")

	// Allow async cache write to complete (NewForTest uses sync write in tests)
	// Check that vectors map was populated
	if len(mc.vectors) == 0 {
		t.Error("expected cache to be populated after Colab hit")
	}
}

func TestEmbed_EmptyTextTFIDF(t *testing.T) {
	mc := newMockCache("")
	mc.endpointErr = errors.New("no endpoint")
	cl := embed.NewForTest(mc)

	vec, err := cl.Embed(context.Background(), "")
	if err != nil {
		t.Fatalf("empty text should produce a zero vector, not error: %v", err)
	}
	// For empty text, all-zero vector (after normalisation it stays zero)
	_ = vec // just verify no panic/error
}

func TestEmbed_CurrentEndpoint(t *testing.T) {
	mc := newMockCache("https://example.ngrok.io")
	cl := embed.NewForTest(mc)
	if ep := cl.CurrentEndpoint(); ep != "https://example.ngrok.io" {
		t.Errorf("expected endpoint to be set, got %q", ep)
	}
}
