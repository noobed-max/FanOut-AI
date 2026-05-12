package handler_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"analytics-service/internal/db"
	"analytics-service/internal/handler"
)

func newHandler(t *testing.T) (*handler.Handler, *mockCache, *mockDB) {
	t.Helper()
	mc := newMockCache()
	md := newMockDB()
	return &handler.Handler{DB: md, Cache: mc}, mc, md
}

// routerWith wraps the handler in a Chi router with URL param support.
func routerWith(h *handler.Handler) http.Handler {
	r := chi.NewRouter()
	r.Get("/analytics/post/{id}", h.GetPostStats)
	r.Get("/analytics/trending/hashtags", h.GetTrendingHashtags)
	r.Get("/healthz/ready", h.Healthz)
	return r
}

func doGET(t *testing.T, router http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

// ─── GetPostStats Tests ───────────────────────────────────────────────────────

func TestGetPostStats_Success(t *testing.T) {
	h, mc, md := newHandler(t)
	md.postStats["post-1"] = &db.PostStat{
		PostID: "post-1", Title: "Hello Go", Slug: "hello-go",
		ViewCount: 100, HashtagCount: 3, PublishedAt: "2025-01-01T00:00:00Z",
	}
	mc.viewCounts["post-1"] = 150 // live counter ahead of mat. view
	mc.uniqueCounts["post-1"] = 42

	r := routerWith(h)
	rr := doGET(t, r, "/analytics/post/post-1")

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp map[string]interface{}
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp["post"] == nil {
		t.Error("expected 'post' key in response")
	}
	if resp["unique_today"] == nil {
		t.Error("expected 'unique_today' key in response")
	}
}

func TestGetPostStats_NotFound(t *testing.T) {
	h, _, _ := newHandler(t)
	r := routerWith(h)
	rr := doGET(t, r, "/analytics/post/missing-post")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}

func TestGetPostStats_LiveViewOverride(t *testing.T) {
	h, mc, md := newHandler(t)
	// Mat. view has 50 views; live counter has 200 (mat. view is stale)
	md.postStats["p1"] = &db.PostStat{PostID: "p1", ViewCount: 50}
	mc.viewCounts["p1"] = 200

	r := routerWith(h)
	rr := doGET(t, r, "/analytics/post/p1")

	var resp struct {
		Post struct {
			ViewCount int64 `json:"view_count"`
		} `json:"post"`
	}
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp.Post.ViewCount != 200 {
		t.Errorf("expected live view count 200, got %d", resp.Post.ViewCount)
	}
}

func TestGetPostStats_MatViewCountPreservedIfHigher(t *testing.T) {
	h, mc, md := newHandler(t)
	// Mat. view is ahead of live counter — shouldn't be overridden
	md.postStats["p2"] = &db.PostStat{PostID: "p2", ViewCount: 500}
	mc.viewCounts["p2"] = 300 // live counter is lower

	r := routerWith(h)
	rr := doGET(t, r, "/analytics/post/p2")

	var resp struct {
		Post struct {
			ViewCount int64 `json:"view_count"`
		} `json:"post"`
	}
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp.Post.ViewCount != 500 {
		t.Errorf("expected mat. view count 500, got %d", resp.Post.ViewCount)
	}
}

func TestGetPostStats_UniqueVisitorCount(t *testing.T) {
	h, mc, md := newHandler(t)
	md.postStats["p3"] = &db.PostStat{PostID: "p3"}
	mc.uniqueCounts["p3"] = 99

	r := routerWith(h)
	rr := doGET(t, r, "/analytics/post/p3")

	var resp struct {
		UniqueToday float64 `json:"unique_today"`
	}
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp.UniqueToday != 99 {
		t.Errorf("expected unique_today=99, got %v", resp.UniqueToday)
	}
}

func TestGetPostStats_DBError(t *testing.T) {
	h, _, md := newHandler(t)
	md.postStatErr = errors.New("db unavailable")

	r := routerWith(h)
	rr := doGET(t, r, "/analytics/post/any-id")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on DB error, got %d", rr.Code)
	}
}

// ─── GetTrendingHashtags Tests ────────────────────────────────────────────────

func TestGetTrendingHashtags_Success(t *testing.T) {
	h, _, md := newHandler(t)
	md.trendingHashtags = []db.TrendingHashtag{
		{ID: 1, Name: "golang", RecentPostCount: 50},
		{ID: 2, Name: "kafka", RecentPostCount: 30},
	}

	r := routerWith(h)
	rr := doGET(t, r, "/analytics/trending/hashtags")
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp struct {
		Hashtags []db.TrendingHashtag `json:"hashtags"`
		Window   string               `json:"window"`
	}
	json.NewDecoder(rr.Body).Decode(&resp)
	if len(resp.Hashtags) != 2 {
		t.Fatalf("expected 2 hashtags, got %d", len(resp.Hashtags))
	}
	if resp.Window != "24h" {
		t.Errorf("expected window=24h, got %q", resp.Window)
	}
}

func TestGetTrendingHashtags_EmptyResult(t *testing.T) {
	h, _, _ := newHandler(t)
	r := routerWith(h)
	rr := doGET(t, r, "/analytics/trending/hashtags")
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 for empty result, got %d", rr.Code)
	}
}

func TestGetTrendingHashtags_LimitParam(t *testing.T) {
	h, _, md := newHandler(t)
	for i := 0; i < 30; i++ {
		md.trendingHashtags = append(md.trendingHashtags, db.TrendingHashtag{
			ID: i, Name: "tag" + string(rune('a'+i%26)), RecentPostCount: 30 - i,
		})
	}

	r := routerWith(h)
	rr := doGET(t, r, "/analytics/trending/hashtags?limit=5")
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	var resp struct {
		Hashtags []db.TrendingHashtag `json:"hashtags"`
	}
	json.NewDecoder(rr.Body).Decode(&resp)
	if len(resp.Hashtags) > 5 {
		t.Errorf("expected at most 5 hashtags with limit=5, got %d", len(resp.Hashtags))
	}
}

func TestGetTrendingHashtags_DBError(t *testing.T) {
	h, _, md := newHandler(t)
	md.trendingErr = errors.New("materialized view missing")

	r := routerWith(h)
	rr := doGET(t, r, "/analytics/trending/hashtags")
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on DB error, got %d", rr.Code)
	}
}

// ─── Health Tests ─────────────────────────────────────────────────────────────

func TestHealthz_OK(t *testing.T) {
	h, _, _ := newHandler(t)
	r := routerWith(h)
	rr := doGET(t, r, "/healthz/ready")
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp["status"] != "ok" {
		t.Errorf("expected status=ok, got %s", resp["status"])
	}
}

func TestHealthz_DBDown(t *testing.T) {
	h, _, md := newHandler(t)
	md.pingErr = errors.New("postgres unreachable")
	r := routerWith(h)
	rr := doGET(t, r, "/healthz/ready")
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for DB down, got %d", rr.Code)
	}
}

func TestHealthz_CacheDown(t *testing.T) {
	h, mc, _ := newHandler(t)
	mc.pingErr = errors.New("valkey connection refused")
	r := routerWith(h)
	rr := doGET(t, r, "/healthz/ready")
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for cache down, got %d", rr.Code)
	}
}
