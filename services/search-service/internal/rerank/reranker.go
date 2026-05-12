package rerank

import (
	"sort"

	"search-service/internal/milvus"
	os "search-service/internal/opensearch"
)

// Result is a single reranked search result.
type Result struct {
	PostID     string  `json:"post_id"`
	FinalScore float64 `json:"final_score"`
}

// Combine normalises ANN and BM25 score lists to [0,1] and linearly blends:
//
//	final = 0.6 × semantic_score + 0.4 × bm25_score
//
// Semantic is weighted higher since natural-language queries benefit more from
// dense vector search than keyword matching.
//
// ANN scores are L2 distances (lower = more similar) — inverted to similarity.
// BM25 scores are non-negative relevance scores (higher = better).
//
// Posts appearing in both result sets receive their blended score;
// posts appearing in only one receive only that component's contribution.
func Combine(annHits []milvus.Hit, bm25Hits []os.Hit, topK int) []Result {
	// ── Normalise ANN (L2 distance → similarity) ──────────────────────────────
	maxANN := float32(1.0)
	for _, h := range annHits {
		if h.Score > maxANN {
			maxANN = h.Score
		}
	}
	annScores := make(map[string]float64, len(annHits))
	for _, h := range annHits {
		// Invert: distance 0 → similarity 1.0, distance maxANN → similarity 0.0
		annScores[h.PostID] = float64(1.0 - h.Score/maxANN)
	}

	// ── Normalise BM25 ────────────────────────────────────────────────────────
	maxBM25 := 1.0
	for _, h := range bm25Hits {
		if h.Score > maxBM25 {
			maxBM25 = h.Score
		}
	}
	bm25Scores := make(map[string]float64, len(bm25Hits))
	for _, h := range bm25Hits {
		bm25Scores[h.PostID] = h.Score / maxBM25
	}

	// ── Union of all post IDs (preserve order: ANN first, then BM25-only) ─────
	seen := make(map[string]bool, len(annHits)+len(bm25Hits))
	allIDs := make([]string, 0, len(annHits)+len(bm25Hits))
	for _, h := range annHits {
		if !seen[h.PostID] {
			seen[h.PostID] = true
			allIDs = append(allIDs, h.PostID)
		}
	}
	for _, h := range bm25Hits {
		if !seen[h.PostID] {
			seen[h.PostID] = true
			allIDs = append(allIDs, h.PostID)
		}
	}

	// ── Linear combination ────────────────────────────────────────────────────
	results := make([]Result, 0, len(allIDs))
	for _, id := range allIDs {
		final := 0.6*annScores[id] + 0.4*bm25Scores[id]
		results = append(results, Result{PostID: id, FinalScore: final})
	}

	// ── Sort descending by final score ────────────────────────────────────────
	sort.Slice(results, func(i, j int) bool {
		return results[i].FinalScore > results[j].FinalScore
	})

	if len(results) > topK {
		results = results[:topK]
	}
	return results
}
