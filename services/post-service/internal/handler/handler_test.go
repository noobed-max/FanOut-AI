package handler_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"post-service/internal/model"
)


// ─── Create Tests ─────────────────────────────────────────────────────────────

func TestCreate_DraftSuccess(t *testing.T) {
	h, _, mk, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"title":   "My First Post",
		"content": tiptapDoc("Hello world"),
		"publish": false,
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	resp := decodeMap(t, rr)
	if resp["status"] != "draft" {
		t.Errorf("expected status=draft, got %q", resp["status"])
	}
	if len(mk.eventsOnTopic("post.published")) != 0 {
		t.Error("draft post must not emit post.published")
	}
}

func TestCreate_PublishSuccess(t *testing.T) {
	h, _, mk, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"title":    "Published Post",
		"content":  tiptapDoc("Content here"),
		"hashtags": []string{"go", "kafka"},
		"publish":  true,
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	evts := mk.eventsOnTopic("post.published")
	if len(evts) != 1 {
		t.Fatalf("expected 1 post.published event, got %d", len(evts))
	}
	if evts[0].AuthorID != "user-1" {
		t.Errorf("wrong author in event: %s", evts[0].AuthorID)
	}
}

func TestCreate_MissingAuthorHeader(t *testing.T) {
	h, _, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"title": "No Author", "content": tiptapDoc("x"),
	}))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing X-User-ID, got %d", rr.Code)
	}
}

func TestCreate_MissingTitle(t *testing.T) {
	h, _, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"content": tiptapDoc("x"),
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing title, got %d", rr.Code)
	}
}

func TestCreate_WhitespaceTitleRejected(t *testing.T) {
	h, _, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"title": "   ", "content": tiptapDoc("x"),
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for whitespace title, got %d", rr.Code)
	}
}

func TestCreate_MissingContent(t *testing.T) {
	h, _, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"title": "No Content",
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing content, got %d", rr.Code)
	}
}

func TestCreate_SlugIsUnique(t *testing.T) {
	h, mdb, _, _ := newHandler(t)
	makeReq := func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
			"title": "Same Title", "content": tiptapDoc("x"), "publish": false,
		}))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-User-ID", "user-1")
		return req
	}
	rr1 := httptest.NewRecorder()
	h.CreatePost(rr1, makeReq())
	rr2 := httptest.NewRecorder()
	h.CreatePost(rr2, makeReq())

	if rr1.Code != http.StatusCreated || rr2.Code != http.StatusCreated {
		t.Fatalf("expected both 201, got %d and %d", rr1.Code, rr2.Code)
	}
	if len(mdb.posts) != 2 {
		t.Errorf("expected 2 distinct posts, got %d", len(mdb.posts))
	}
}

func TestCreate_HashtagsStoredAndReturned(t *testing.T) {
	h, mdb, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"title": "Tagged Post", "content": tiptapDoc("x"),
		"hashtags": []string{"go", "microservices"}, "publish": false,
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rr.Code)
	}
	// At least one post should have hashtags stored
	found := false
	for id, tags := range mdb.hashtags {
		if id != "" && len(tags) == 2 {
			found = true
			break
		}
	}
	if !found {
		t.Error("hashtags were not stored in DB")
	}
}

func TestCreate_CelebrityEmitsFeedInvalidate(t *testing.T) {
	h, mdb, mk, _ := newHandler(t)
	mdb.celebrities["celeb-1"] = true

	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"title": "Celebrity Post", "content": tiptapDoc("x"), "publish": true,
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "celeb-1")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rr.Code)
	}
	if len(mk.eventsOnTopic("feed.invalidate")) == 0 {
		t.Error("celebrity post must emit feed.invalidate")
	}
}

func TestCreate_NonCelebrityNoFeedInvalidate(t *testing.T) {
	h, _, mk, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"title": "Normal Post", "content": tiptapDoc("x"), "publish": true,
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)

	if len(mk.eventsOnTopic("feed.invalidate")) != 0 {
		t.Error("non-celebrity must not emit feed.invalidate")
	}
}

func TestCreate_DBError(t *testing.T) {
	h, mdb, _, _ := newHandler(t)
	mdb.createErr = errors.New("db unavailable")
	req := httptest.NewRequest(http.MethodPost, "/posts", jsonBody(map[string]any{
		"title": "Will Fail", "content": tiptapDoc("x"),
	}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.CreatePost(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rr.Code)
	}
}

// ─── Get Tests ────────────────────────────────────────────────────────────────

func seedPost(t *testing.T, mdb *mockDB, id, slug, authorID, status string) *mockDB {
	t.Helper()
	p := &model.Post{
		ID: id, AuthorID: authorID, Title: "Test Post",
		Slug: slug, Status: status, Content: tiptapDoc("body"),
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	mdb.posts[id] = p
	mdb.postsBySlug[slug] = p
	return mdb
}

func TestGet_Success(t *testing.T) {
	h, mdb, _, _ := newHandler(t)
	seedPost(t, mdb, "p1", "test-post-abc123", "user-1", "published")

	req := withChiParam(
		httptest.NewRequest(http.MethodGet, "/posts/test-post-abc123", nil),
		"slug", "test-post-abc123",
	)
	rr := httptest.NewRecorder()
	h.GetPost(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	resp := decodeMap(t, rr)
	if resp["slug"] != "test-post-abc123" {
		t.Errorf("wrong slug in response: %v", resp["slug"])
	}
}

func TestGet_NotFound(t *testing.T) {
	h, _, _, _ := newHandler(t)
	req := withChiParam(
		httptest.NewRequest(http.MethodGet, "/posts/nonexistent", nil),
		"slug", "nonexistent",
	)
	rr := httptest.NewRecorder()
	h.GetPost(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}

func TestGet_SoftDeletedReturns404(t *testing.T) {
	h, mdb, _, _ := newHandler(t)
	seedPost(t, mdb, "p2", "deleted-post", "user-1", "deleted")

	req := withChiParam(
		httptest.NewRequest(http.MethodGet, "/posts/deleted-post", nil),
		"slug", "deleted-post",
	)
	rr := httptest.NewRecorder()
	h.GetPost(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("soft-deleted post must return 404, got %d", rr.Code)
	}
}

func TestGet_HashtagsAttached(t *testing.T) {
	h, mdb, _, _ := newHandler(t)
	seedPost(t, mdb, "p3", "tagged-slug", "user-1", "published")
	mdb.hashtags["p3"] = []string{"go", "kafka"}

	req := withChiParam(
		httptest.NewRequest(http.MethodGet, "/posts/tagged-slug", nil),
		"slug", "tagged-slug",
	)
	rr := httptest.NewRecorder()
	h.GetPost(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	var post model.Post
	json.NewDecoder(strings.NewReader(rr.Body.String())).Decode(&post)
	if len(post.Hashtags) != 2 {
		t.Errorf("expected 2 hashtags, got %d", len(post.Hashtags))
	}
}

// ─── Delete Tests ─────────────────────────────────────────────────────────────

func TestDelete_Success(t *testing.T) {
	h, mdb, mk, _ := newHandler(t)
	seedPost(t, mdb, "p4", "del-slug", "user-1", "published")

	req := withChiParam(
		httptest.NewRequest(http.MethodDelete, "/posts/p4", nil),
		"id", "p4",
	)
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.DeletePost(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rr.Code)
	}
	if mdb.posts["p4"].Status != "deleted" {
		t.Error("post status should be 'deleted' after soft delete")
	}
	if len(mk.eventsOnTopic("post.deleted")) != 1 {
		t.Error("expected post.deleted Kafka event")
	}
}

func TestDelete_WrongAuthor(t *testing.T) {
	h, mdb, _, _ := newHandler(t)
	seedPost(t, mdb, "p5", "own-slug", "owner-1", "published")

	req := withChiParam(
		httptest.NewRequest(http.MethodDelete, "/posts/p5", nil),
		"id", "p5",
	)
	req.Header.Set("X-User-ID", "attacker-2")
	rr := httptest.NewRecorder()
	h.DeletePost(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for wrong author, got %d", rr.Code)
	}
	if mdb.posts["p5"].Status == "deleted" {
		t.Error("post must NOT be deleted by wrong author")
	}
}

func TestDelete_MissingAuthorHeader(t *testing.T) {
	h, _, _, _ := newHandler(t)
	req := withChiParam(
		httptest.NewRequest(http.MethodDelete, "/posts/p1", nil),
		"id", "p1",
	)
	rr := httptest.NewRecorder()
	h.DeletePost(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing X-User-ID, got %d", rr.Code)
	}
}

// ─── Health Tests ─────────────────────────────────────────────────────────────

func TestHealthz_OK(t *testing.T) {
	h, _, _, _ := newHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
	rr := httptest.NewRecorder()
	h.Healthz(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	resp := decodeMap(t, rr)
	if resp["status"] != "ok" {
		t.Errorf("expected status=ok, got %v", resp["status"])
	}
}

func TestHealthz_DBDown(t *testing.T) {
	h, mdb, _, _ := newHandler(t)
	mdb.pingErr = errors.New("connection refused")
	req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
	rr := httptest.NewRecorder()
	h.Healthz(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rr.Code)
	}
}
