package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"search-service/internal/handler"
	"search-service/internal/milvus"
	"search-service/internal/opensearch"
	"search-service/internal/rerank"
)

func newHandler(t *testing.T) (*handler.Handler, *mockEmbed, *mockMilvus, *mockOpenSearch) {
	t.Helper()
	me := &mockEmbed{vec: testVec()}
	mm := &mockMilvus{}
	mo := &mockOpenSearch{}
	return &handler.Handler{Embed: me, Milvus: mm, OpenSearch: mo}, me, mm, mo
}

func decodeSearch(t *testing.T, rr *httptest.ResponseRecorder) handler.SearchResponse {
	t.Helper()
	var resp handler.SearchResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v — body: %s", err, rr.Body.String())
	}
	return resp
}

// ─── Search Handler Tests ─────────────────────────────────────────────────────

func TestSearch_MissingQuery(t *testing.T) {
	h, _, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/search", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing q, got %d", rr.Code)
	}
}

func TestSearch_Success(t *testing.T) {
	h, _, mm, mo := newHandler(t)
	mm.hits = []milvus.Hit{{PostID: "p1", Score: 0.2}, {PostID: "p2", Score: 0.5}}
	mo.hits = []opensearch.Hit{{PostID: "p1", Score: 4.0}, {PostID: "p3", Score: 2.0}}

	req := httptest.NewRequest(http.MethodGet, "/search?q=golang+microservices", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	resp := decodeSearch(t, rr)
	if len(resp.Results) == 0 {
		t.Error("expected non-empty results")
	}
	if len(resp.PostIDs) != len(resp.Results) {
		t.Errorf("post_ids length %d != results length %d", len(resp.PostIDs), len(resp.Results))
	}
}

func TestSearch_EmbeddingServiceDown(t *testing.T) {
	h, me, _, _ := newHandler(t)
	me.err = errEmbedDown
	me.vec = nil

	req := httptest.NewRequest(http.MethodGet, "/search?q=test", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when embed is down, got %d", rr.Code)
	}
}

func TestSearch_BothBackendsDown(t *testing.T) {
	h, _, mm, mo := newHandler(t)
	mm.err = errMilvusDown
	mo.err = errOSDown

	req := httptest.NewRequest(http.MethodGet, "/search?q=test", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when both backends down, got %d", rr.Code)
	}
}

func TestSearch_OnlyANNDown(t *testing.T) {
	h, _, mm, mo := newHandler(t)
	mm.err = errMilvusDown
	mo.hits = []opensearch.Hit{{PostID: "bm25-only", Score: 5.0}}

	req := httptest.NewRequest(http.MethodGet, "/search?q=test", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 when only ANN is down, got %d: %s", rr.Code, rr.Body.String())
	}
	resp := decodeSearch(t, rr)
	if len(resp.Results) == 0 {
		t.Error("expected BM25-only results when ANN is down")
	}
}

func TestSearch_OnlyBM25Down(t *testing.T) {
	h, _, mm, mo := newHandler(t)
	mo.err = errOSDown
	mm.hits = []milvus.Hit{{PostID: "ann-only", Score: 0.1}}

	req := httptest.NewRequest(http.MethodGet, "/search?q=test", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 when only BM25 is down, got %d: %s", rr.Code, rr.Body.String())
	}
}

func TestSearch_HashtagFilterPropagated(t *testing.T) {
	h, _, mm, mo := newHandler(t)
	mm.hits = []milvus.Hit{{PostID: "p1", Score: 0.3}}
	mo.hits = []opensearch.Hit{}

	req := httptest.NewRequest(http.MethodGet, "/search?q=test&hashtag=golang", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	if mo.lastHashtag != "golang" {
		t.Errorf("hashtag not propagated to BM25, got %q", mo.lastHashtag)
	}
}

func TestSearch_AuthorFilterPropagated(t *testing.T) {
	h, _, mm, mo := newHandler(t)
	mm.hits = []milvus.Hit{{PostID: "p1", Score: 0.2}}
	mo.hits = []opensearch.Hit{}

	req := httptest.NewRequest(http.MethodGet, "/search?q=test&author=johndoe", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	if mo.lastAuthor != "johndoe" {
		t.Errorf("author not propagated to BM25, got %q", mo.lastAuthor)
	}
}

func TestSearch_LimitDefault20(t *testing.T) {
	h, _, mm, _ := newHandler(t)
	// Seed 30 ANN hits
	hits := make([]milvus.Hit, 30)
	for i := range hits {
		hits[i] = milvus.Hit{PostID: "p" + string(rune('A'+i%26)), Score: float32(i)}
	}
	mm.hits = hits

	req := httptest.NewRequest(http.MethodGet, "/search?q=test", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	resp := decodeSearch(t, rr)
	if len(resp.Results) > 20 {
		t.Errorf("default limit should be 20, got %d", len(resp.Results))
	}
}

func TestSearch_LimitClamped50(t *testing.T) {
	h, _, mm, _ := newHandler(t)
	hits := make([]milvus.Hit, 200)
	for i := range hits {
		hits[i] = milvus.Hit{PostID: "x" + string(rune('a'+i%26)), Score: float32(i)}
	}
	mm.hits = hits

	req := httptest.NewRequest(http.MethodGet, "/search?q=test&limit=200", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	resp := decodeSearch(t, rr)
	if len(resp.Results) > 50 {
		t.Errorf("limit clamped to 50, got %d", len(resp.Results))
	}
}

func TestSearch_ResultsSortedByFinalScore(t *testing.T) {
	h, _, mm, mo := newHandler(t)
	mm.hits = []milvus.Hit{
		{PostID: "low-sem", Score: 0.9},
		{PostID: "high-sem", Score: 0.1},
	}
	mo.hits = []opensearch.Hit{
		{PostID: "low-bm25", Score: 1.0},
		{PostID: "high-bm25", Score: 10.0},
	}

	req := httptest.NewRequest(http.MethodGet, "/search?q=test", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	resp := decodeSearch(t, rr)
	for i := 1; i < len(resp.Results); i++ {
		if resp.Results[i].FinalScore > resp.Results[i-1].FinalScore {
			t.Errorf("results not sorted desc at [%d]: %.4f > %.4f",
				i, resp.Results[i].FinalScore, resp.Results[i-1].FinalScore)
		}
	}
}

func TestSearch_PostIDsMatchResults(t *testing.T) {
	h, _, mm, _ := newHandler(t)
	mm.hits = []milvus.Hit{
		{PostID: "r1", Score: 0.1},
		{PostID: "r2", Score: 0.3},
	}

	req := httptest.NewRequest(http.MethodGet, "/search?q=test", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	resp := decodeSearch(t, rr)
	if len(resp.PostIDs) != len(resp.Results) {
		t.Fatalf("post_ids len %d != results len %d", len(resp.PostIDs), len(resp.Results))
	}
	for i, r := range resp.Results {
		if resp.PostIDs[i] != r.PostID {
			t.Errorf("post_ids[%d]=%s != results[%d].post_id=%s", i, resp.PostIDs[i], i, r.PostID)
		}
	}
}

func TestSearch_EmptyResultsOK(t *testing.T) {
	h, _, _, _ := newHandler(t)
	// Both return empty hits
	req := httptest.NewRequest(http.MethodGet, "/search?q=very+obscure+query", nil)
	rr := httptest.NewRecorder()
	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 for no results, got %d", rr.Code)
	}
	resp := decodeSearch(t, rr)
	if resp.Results == nil {
		// nil is fine, but let's ensure post_ids is also empty
		if len(resp.PostIDs) != 0 {
			t.Error("post_ids should be empty when results are empty")
		}
	}
}

// Keep rerank imported for type usage
var _ rerank.Result

// ─── Health Handler Tests ─────────────────────────────────────────────────────

func TestHealthz_OK(t *testing.T) {
	h, _, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
	rr := httptest.NewRecorder()
	h.Healthz(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp["status"] != "ok" {
		t.Errorf("expected status=ok, got %v", resp["status"])
	}
}

func TestHealthz_MilvusDown(t *testing.T) {
	h, _, mm, _ := newHandler(t)
	mm.pingErr = errMilvusDown
	req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
	rr := httptest.NewRecorder()
	h.Healthz(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for milvus down, got %d", rr.Code)
	}
}

func TestHealthz_OpenSearchDown(t *testing.T) {
	h, _, _, mo := newHandler(t)
	mo.pingErr = errOSDown
	req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
	rr := httptest.NewRecorder()
	h.Healthz(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for opensearch down, got %d", rr.Code)
	}
}
