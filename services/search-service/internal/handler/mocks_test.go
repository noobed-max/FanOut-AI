package handler_test

import (
	"context"
	"errors"
	"fmt"

	"search-service/internal/embed"
	"search-service/internal/milvus"
	"search-service/internal/opensearch"
)

// ─── Mock Embed Client ────────────────────────────────────────────────────────

type mockEmbed struct {
	vec      []float32
	err      error
	callCount int
}

func (m *mockEmbed) GetEmbedding(_ context.Context, _ string) ([]float32, error) {
	m.callCount++
	return m.vec, m.err
}

// ─── Mock Milvus Client ───────────────────────────────────────────────────────

type mockMilvus struct {
	hits []milvus.Hit
	err  error
	pingErr error
}

func (m *mockMilvus) ANNSearch(_ context.Context, _ []float32, _ int) ([]milvus.Hit, error) {
	return m.hits, m.err
}

func (m *mockMilvus) Ping(_ context.Context) error { return m.pingErr }

// ─── Mock OpenSearch Client ───────────────────────────────────────────────────

type mockOpenSearch struct {
	hits     []opensearch.Hit
	err      error
	pingErr  error
	// Captures filter params passed by caller for assertion
	lastHashtag string
	lastAuthor  string
}

func (m *mockOpenSearch) BM25Search(_ context.Context, _, hashtag, author string, _ int) ([]opensearch.Hit, error) {
	m.lastHashtag = hashtag
	m.lastAuthor = author
	return m.hits, m.err
}

func (m *mockOpenSearch) Ping(_ context.Context) error { return m.pingErr }

// ─── Compile-time interface guards ────────────────────────────────────────────

var _ embed.Client = (*mockEmbed)(nil)
var _ milvus.Client = (*mockMilvus)(nil)
var _ opensearch.Client = (*mockOpenSearch)(nil)

// ─── Default test vector ──────────────────────────────────────────────────────

func testVec() []float32 {
	vec := make([]float32, 384)
	for i := range vec {
		vec[i] = float32(i) / 384.0
	}
	return vec
}

// ─── Sentinel errors ──────────────────────────────────────────────────────────

var (
	errEmbedDown  = errors.New("colab ngrok unreachable")
	errMilvusDown = errors.New("milvus connection timeout")
	errOSDown     = errors.New("opensearch unavailable")
)

// Keep fmt imported
var _ = fmt.Sprintf
