package handler_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"feed-service/internal/handler"
	"feed-service/internal/model"
)

func newHandler(t *testing.T) (*handler.Handler, *mockCache, *mockDB) {
	t.Helper()
	mc := newMockCache()
	md := newMockDB()
	return &handler.Handler{Cache: mc, DB: md}, mc, md
}

func decodeResp(t *testing.T, rr *httptest.ResponseRecorder) handler.FeedResponse {
	t.Helper()
	var resp handler.FeedResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v — body: %s", err, rr.Body.String())
	}
	return resp
}

func seedPersonalFeed(mc *mockCache, userID string, posts []model.PostMeta) {
	for _, pm := range posts {
		mc.personalFeed[userID] = append(mc.personalFeed[userID], zEntry{float64(pm.PublishedAt), pm.PostID})
		mc.postMeta[pm.PostID] = pm
	}
}

func makePost(id string, tsMs int64) model.PostMeta {
	return model.PostMeta{
		PostID: id, Title: "Post " + id, Slug: id + "-slug",
		AuthorID: "author-1", AuthorName: "Author One",
		PublishedAt: tsMs,
	}
}

// ─── Feed Handler Tests ───────────────────────────────────────────────────────

func TestFeed_MissingUserID(t *testing.T) {
	h, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing X-User-ID, got %d", rr.Code)
	}
}

func TestFeed_Success(t *testing.T) {
	h, mc, _ := newHandler(t)
	now := time.Now().UnixMilli()
	posts := []model.PostMeta{
		makePost("p1", now-1000),
		makePost("p2", now-2000),
	}
	seedPersonalFeed(mc, "user-1", posts)

	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	resp := decodeResp(t, rr)
	if len(resp.Posts) != 2 {
		t.Fatalf("expected 2 posts, got %d", len(resp.Posts))
	}
}

func TestFeed_EmptyPersonalFeedFallsBackToGlobal(t *testing.T) {
	h, mc, _ := newHandler(t)
	now := time.Now().UnixMilli()
	// No personal feed; seed global
	mc.globalFeed = []zEntry{
		{float64(now - 100), "global-1"},
		{float64(now - 200), "global-2"},
	}
	mc.postMeta["global-1"] = makePost("global-1", now-100)
	mc.postMeta["global-2"] = makePost("global-2", now-200)

	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req.Header.Set("X-User-ID", "user-cold")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	resp := decodeResp(t, rr)
	if len(resp.Posts) == 0 {
		t.Error("expected global feed posts on cold start, got none")
	}
}

func TestFeed_LimitDefault20(t *testing.T) {
	h, mc, _ := newHandler(t)
	now := time.Now().UnixMilli()
	for i := 0; i < 30; i++ {
		id := "p" + string(rune('a'+i))
		ts := now - int64(i*1000)
		mc.personalFeed["user-1"] = append(mc.personalFeed["user-1"], zEntry{float64(ts), id})
		mc.postMeta[id] = makePost(id, ts)
	}
	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	resp := decodeResp(t, rr)
	if len(resp.Posts) > 20 {
		t.Errorf("default limit should be 20, got %d", len(resp.Posts))
	}
}

func TestFeed_LimitClamped50(t *testing.T) {
	h, mc, _ := newHandler(t)
	now := time.Now().UnixMilli()
	for i := 0; i < 60; i++ {
		id := "post-" + string(rune('A'+i%26)) + string(rune('0'+i%10))
		ts := now - int64(i*1000)
		mc.personalFeed["user-1"] = append(mc.personalFeed["user-1"], zEntry{float64(ts), id})
		mc.postMeta[id] = makePost(id, ts)
	}
	req := httptest.NewRequest(http.MethodGet, "/feed?limit=100", nil)
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	resp := decodeResp(t, rr)
	if len(resp.Posts) > 50 {
		t.Errorf("limit should be clamped to 50, got %d", len(resp.Posts))
	}
}

func TestFeed_NextCursorPresent(t *testing.T) {
	h, mc, _ := newHandler(t)
	now := time.Now().UnixMilli()
	seedPersonalFeed(mc, "user-1", []model.PostMeta{makePost("p1", now-500)})

	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	resp := decodeResp(t, rr)
	if resp.NextCursor == "" {
		t.Error("next_cursor should not be empty when posts are returned")
	}
}

func TestFeed_EmptyFeedReturnsEmptyPosts(t *testing.T) {
	h, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req.Header.Set("X-User-ID", "user-nobody")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
}

func TestFeed_DuplicatesRemovedFromMerge(t *testing.T) {
	h, mc, _ := newHandler(t)
	now := time.Now().UnixMilli()

	// Same post in personal feed AND global feed
	sharedPost := makePost("shared-p1", now-100)
	mc.personalFeed["user-1"] = []zEntry{{float64(now - 100), "shared-p1"}}
	mc.globalFeed = []zEntry{{float64(now - 100), "shared-p1"}}
	mc.postMeta["shared-p1"] = sharedPost

	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	resp := decodeResp(t, rr)
	seen := make(map[string]int)
	for _, p := range resp.Posts {
		seen[p.PostID]++
	}
	if seen["shared-p1"] > 1 {
		t.Errorf("shared-p1 appears %d times, expected 1", seen["shared-p1"])
	}
}

func TestFeed_CelebPostsMerged(t *testing.T) {
	h, mc, _ := newHandler(t)
	now := time.Now().UnixMilli()

	// User follows celebrity "celeb-1"
	mc.celebFollows["user-1"] = []string{"celeb-1"}
	mc.authorPosts["celeb-1"] = []zEntry{{float64(now - 500), "celeb-post-1"}}
	mc.postMeta["celeb-post-1"] = makePost("celeb-post-1", now-500)

	// User also has personal feed
	seedPersonalFeed(mc, "user-1", []model.PostMeta{makePost("personal-p1", now-1000)})

	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	resp := decodeResp(t, rr)
	ids := make(map[string]bool)
	for _, p := range resp.Posts {
		ids[p.PostID] = true
	}
	if !ids["celeb-post-1"] {
		t.Error("celeb post should appear in merged feed")
	}
	if !ids["personal-p1"] {
		t.Error("personal post should appear in merged feed")
	}
}

func TestFeed_SortedByPublishedAtDesc(t *testing.T) {
	h, mc, _ := newHandler(t)
	now := time.Now().UnixMilli()
	posts := []model.PostMeta{
		makePost("old", now-3000),
		makePost("new", now-1000),
		makePost("mid", now-2000),
	}
	seedPersonalFeed(mc, "user-sort", posts)

	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req.Header.Set("X-User-ID", "user-sort")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	resp := decodeResp(t, rr)
	if len(resp.Posts) < 2 {
		t.Fatalf("expected posts, got %d", len(resp.Posts))
	}
	for i := 1; i < len(resp.Posts); i++ {
		if resp.Posts[i].PublishedAt > resp.Posts[i-1].PublishedAt {
			t.Errorf("posts not sorted desc: posts[%d].PublishedAt=%d > posts[%d].PublishedAt=%d",
				i, resp.Posts[i].PublishedAt, i-1, resp.Posts[i-1].PublishedAt)
		}
	}
}

func TestFeed_CacheMissFallsBackToDB(t *testing.T) {
	h, mc, md := newHandler(t)
	now := time.Now().UnixMilli()

	// Post ID in personal feed but NOT in cache
	mc.personalFeed["user-1"] = []zEntry{{float64(now - 1000), "db-post-1"}}
	// DB has the data
	md.postMeta["db-post-1"] = makePost("db-post-1", now-1000)

	req := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.GetFeed(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	resp := decodeResp(t, rr)
	found := false
	for _, p := range resp.Posts {
		if p.PostID == "db-post-1" {
			found = true
		}
	}
	if !found {
		t.Error("cache miss post should be recovered from DB")
	}
}

func TestFeed_CursorPagination(t *testing.T) {
	h, mc, _ := newHandler(t)
	now := time.Now().UnixMilli()
	for i := 1; i <= 5; i++ {
		id := "pg-" + string(rune('0'+i))
		ts := now - int64(i*1000)
		mc.personalFeed["user-page"] = append(mc.personalFeed["user-page"], zEntry{float64(ts), id})
		mc.postMeta[id] = makePost(id, ts)
	}

	// First page with limit=2
	req1 := httptest.NewRequest(http.MethodGet, "/feed?limit=2", nil)
	req1.Header.Set("X-User-ID", "user-page")
	rr1 := httptest.NewRecorder()
	h.GetFeed(rr1, req1)
	resp1 := decodeResp(t, rr1)

	if len(resp1.Posts) != 2 {
		t.Fatalf("expected 2 posts on first page, got %d", len(resp1.Posts))
	}
	if resp1.NextCursor == "" {
		t.Fatal("expected next_cursor for pagination")
	}

	// Second page using cursor
	req2 := httptest.NewRequest(http.MethodGet, "/feed?limit=2&cursor="+resp1.NextCursor, nil)
	req2.Header.Set("X-User-ID", "user-page")
	rr2 := httptest.NewRecorder()
	h.GetFeed(rr2, req2)
	resp2 := decodeResp(t, rr2)

	// Second page must not repeat first-page posts
	firstPageIDs := make(map[string]bool)
	for _, p := range resp1.Posts {
		firstPageIDs[p.PostID] = true
	}
	for _, p := range resp2.Posts {
		if firstPageIDs[p.PostID] {
			t.Errorf("post %s appears on both pages (pagination broken)", p.PostID)
		}
	}
}

// ─── Health Tests ─────────────────────────────────────────────────────────────

func TestHealthz_OK(t *testing.T) {
	h, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
	rr := httptest.NewRecorder()
	h.Healthz(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp["status"] != "ok" {
		t.Errorf("expected status=ok, got %v", resp["status"])
	}
}

func TestHealthz_CacheDown(t *testing.T) {
	h, mc, _ := newHandler(t)
	mc.pingErr = errors.New("connection refused")
	req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
	rr := httptest.NewRecorder()
	h.Healthz(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rr.Code)
	}
}

func TestHealthz_DBDown(t *testing.T) {
	h, _, md := newHandler(t)
	md.pingErr = errors.New("pq: connection refused")
	req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
	rr := httptest.NewRecorder()
	h.Healthz(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rr.Code)
	}
}

// Keep time import used
var _ = time.Now
