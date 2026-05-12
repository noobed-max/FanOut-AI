package rerank_test

import (
	"testing"

	"search-service/internal/milvus"
	"search-service/internal/opensearch"
	"search-service/internal/rerank"
)

func TestCombine_BothSources(t *testing.T) {
	ann := []milvus.Hit{
		{PostID: "p1", Score: 0.2}, // low dist = high sim
		{PostID: "p2", Score: 0.8},
	}
	bm25 := []opensearch.Hit{
		{PostID: "p1", Score: 5.0},
		{PostID: "p3", Score: 3.0},
	}
	results := rerank.Combine(ann, bm25, 10)
	if len(results) == 0 {
		t.Fatal("expected results, got none")
	}
	// p1 should score highest — top in both lists
	if results[0].PostID != "p1" {
		t.Errorf("expected p1 first, got %s (score=%.4f)", results[0].PostID, results[0].FinalScore)
	}
}

func TestCombine_ANNOnly(t *testing.T) {
	ann := []milvus.Hit{
		{PostID: "a1", Score: 0.1},
		{PostID: "a2", Score: 0.5},
	}
	results := rerank.Combine(ann, nil, 10)
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	// a1 has lower L2 distance → higher ANN score → should be first
	if results[0].PostID != "a1" {
		t.Errorf("expected a1 first (lower distance), got %s", results[0].PostID)
	}
}

func TestCombine_BM25Only(t *testing.T) {
	bm25 := []opensearch.Hit{
		{PostID: "b1", Score: 10.0},
		{PostID: "b2", Score: 3.0},
	}
	results := rerank.Combine(nil, bm25, 10)
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if results[0].PostID != "b1" {
		t.Errorf("expected b1 first, got %s", results[0].PostID)
	}
}

func TestCombine_TopKTrimmed(t *testing.T) {
	ann := make([]milvus.Hit, 10)
	for i := range ann {
		ann[i] = milvus.Hit{PostID: "p" + string(rune('0'+i)), Score: float32(i)}
	}
	results := rerank.Combine(ann, nil, 3)
	if len(results) != 3 {
		t.Fatalf("expected 3 results (topK=3), got %d", len(results))
	}
}

func TestCombine_SortedDescending(t *testing.T) {
	ann := []milvus.Hit{
		{PostID: "worst", Score: 0.9},
		{PostID: "best", Score: 0.1},
		{PostID: "mid", Score: 0.5},
	}
	results := rerank.Combine(ann, nil, 10)
	for i := 1; i < len(results); i++ {
		if results[i].FinalScore > results[i-1].FinalScore {
			t.Errorf("not sorted desc at [%d]: %.4f > %.4f",
				i, results[i].FinalScore, results[i-1].FinalScore)
		}
	}
}

func TestCombine_DeduplicatesOverlap(t *testing.T) {
	ann := []milvus.Hit{{PostID: "shared", Score: 0.2}}
	bm25 := []opensearch.Hit{{PostID: "shared", Score: 5.0}}
	results := rerank.Combine(ann, bm25, 10)
	count := 0
	for _, r := range results {
		if r.PostID == "shared" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("shared post appears %d times, expected 1", count)
	}
}

func TestCombine_NormalisesANNInverted(t *testing.T) {
	// Post A: very close (score 0) → similarity 1.0
	// Post B: very far (score = max) → similarity ~0
	ann := []milvus.Hit{
		{PostID: "near", Score: 0.0},
		{PostID: "far", Score: 100.0},
	}
	results := rerank.Combine(ann, nil, 10)
	// "near" should have higher final score
	if len(results) < 2 {
		t.Fatal("expected 2 results")
	}
	if results[0].PostID != "near" {
		t.Errorf("expected 'near' first (lowest L2), got %s", results[0].PostID)
	}
}

func TestCombine_NormalisesBM25(t *testing.T) {
	bm25 := []opensearch.Hit{
		{PostID: "high", Score: 100.0},
		{PostID: "low", Score: 1.0},
	}
	results := rerank.Combine(nil, bm25, 10)
	if results[0].PostID != "high" {
		t.Errorf("expected 'high' first (best BM25), got %s", results[0].PostID)
	}
}

func TestCombine_EmptyInputs(t *testing.T) {
	results := rerank.Combine(nil, nil, 10)
	if len(results) != 0 {
		t.Errorf("expected empty result for empty inputs, got %d", len(results))
	}
}

func TestCombine_OverlapScoreIsHigherThanEitherAlone(t *testing.T) {
	// A post in both lists should outscore a post in only one
	ann := []milvus.Hit{
		{PostID: "overlap", Score: 0.1},
		{PostID: "ann-only", Score: 0.05}, // slightly better ANN
	}
	bm25 := []opensearch.Hit{
		{PostID: "overlap", Score: 5.0},
	}
	results := rerank.Combine(ann, bm25, 10)
	// overlap should be first since it contributes both components
	if results[0].PostID != "overlap" {
		t.Errorf("overlap post should rank first (both sources), got %s", results[0].PostID)
	}
}
