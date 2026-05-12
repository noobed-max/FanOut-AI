package handler

import (
	"net/http"
	"strconv"
	"sync"

	"search-service/internal/milvus"
	"search-service/internal/opensearch"
	"search-service/internal/rerank"
)

const (
	defaultLimit = 20
	maxLimit     = 50
)

// SearchResponse is the JSON response body for GET /search.
type SearchResponse struct {
	Results []rerank.Result `json:"results"`
	PostIDs []string        `json:"post_ids"`
}

// Search handles GET /search?q=&hashtag=&author=&limit=
//
// 4-step hybrid search pipeline:
//  1. Embed query → 384-dim float32 vector (Valkey cache → Colab HTTP)
//  2. Parallel ANN search (Milvus) + BM25 search (OpenSearch)
//  3. Linear rerank: 0.6 × semantic + 0.4 × keyword
//  4. Return ranked {post_id, final_score} list + flat post_ids array
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		http.Error(w, "q parameter is required", http.StatusBadRequest)
		return
	}
	hashtag := r.URL.Query().Get("hashtag")
	author := r.URL.Query().Get("author")

	topK := defaultLimit
	if ls := r.URL.Query().Get("limit"); ls != "" {
		if n, err := strconv.Atoi(ls); err == nil && n > 0 {
			if n > maxLimit {
				n = maxLimit
			}
			topK = n
		}
	}

	ctx := r.Context()

	// ── Step 1: Embed query ───────────────────────────────────────────────────
	vec, err := h.Embed.GetEmbedding(ctx, q)
	if err != nil {
		http.Error(w, "embedding service unavailable: "+err.Error(), http.StatusServiceUnavailable)
		return
	}

	// ── Step 2: Parallel ANN (Milvus) + BM25 (OpenSearch) ────────────────────
	var (
		wg      sync.WaitGroup
		annHits []milvus.Hit
		bm25Hits []opensearch.Hit
		annErr  error
		bm25Err error
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		annHits, annErr = h.Milvus.ANNSearch(ctx, vec, topK*2)
	}()
	go func() {
		defer wg.Done()
		bm25Hits, bm25Err = h.OpenSearch.BM25Search(ctx, q, hashtag, author, topK*2)
	}()
	wg.Wait()

	// Both backends down → 503
	if annErr != nil && bm25Err != nil {
		http.Error(w, "all search backends unavailable", http.StatusServiceUnavailable)
		return
	}
	// Partial failure: log but continue with whatever we have
	// (nil slices are fine — Combine handles empty inputs)

	// ── Step 3: Linear rerank ─────────────────────────────────────────────────
	ranked := rerank.Combine(annHits, bm25Hits, topK)

	// ── Step 4: Build response ────────────────────────────────────────────────
	postIDs := make([]string, len(ranked))
	for i, res := range ranked {
		postIDs[i] = res.PostID
	}

	writeJSON(w, http.StatusOK, SearchResponse{
		Results: ranked,
		PostIDs: postIDs,
	})
}
