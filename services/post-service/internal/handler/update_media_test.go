package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ─── Update Tests ─────────────────────────────────────────────────────────────

func TestUpdate_TitleOnly(t *testing.T) {
	h, mdb, mk, _ := newHandler(t)
	seedPost(t, mdb, "u1", "orig-slug", "user-1", "published")

	newTitle := "Updated Title"
	body := jsonBody(map[string]any{"title": newTitle})
	req := withChiParam(
		httptest.NewRequest(http.MethodPatch, "/posts/u1", body),
		"id", "u1",
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.UpdatePost(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if mdb.posts["u1"].Title != newTitle {
		t.Errorf("title not updated: %s", mdb.posts["u1"].Title)
	}
	if len(mk.eventsOnTopic("post.edited")) != 1 {
		t.Error("expected post.edited Kafka event")
	}
}

func TestUpdate_PublishDraft(t *testing.T) {
	h, mdb, mk, _ := newHandler(t)
	seedPost(t, mdb, "u2", "draft-slug", "user-1", "draft")

	pub := true
	body := jsonBody(map[string]any{"publish": pub})
	req := withChiParam(
		httptest.NewRequest(http.MethodPatch, "/posts/u2", body),
		"id", "u2",
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.UpdatePost(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if mdb.posts["u2"].Status != "published" {
		t.Errorf("expected status=published, got %s", mdb.posts["u2"].Status)
	}
	if len(mk.eventsOnTopic("post.edited")) == 0 {
		t.Error("expected post.edited event on publish")
	}
}

func TestUpdate_WrongAuthorReturns404(t *testing.T) {
	h, mdb, _, _ := newHandler(t)
	seedPost(t, mdb, "u3", "secure-slug", "owner-1", "published")

	body := jsonBody(map[string]any{"title": "Hijacked"})
	req := withChiParam(
		httptest.NewRequest(http.MethodPatch, "/posts/u3", body),
		"id", "u3",
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "attacker-2")
	rr := httptest.NewRecorder()
	h.UpdatePost(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for wrong author, got %d", rr.Code)
	}
	if mdb.posts["u3"].Title == "Hijacked" {
		t.Error("title must not be changed by wrong author")
	}
}

func TestUpdate_NotFound(t *testing.T) {
	h, _, _, _ := newHandler(t)
	body := jsonBody(map[string]any{"title": "Ghost"})
	req := withChiParam(
		httptest.NewRequest(http.MethodPatch, "/posts/ghost", body),
		"id", "ghost",
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "user-1")
	rr := httptest.NewRecorder()
	h.UpdatePost(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for non-existent post, got %d", rr.Code)
	}
}

func TestUpdate_CelebrityEmitsFeedInvalidate(t *testing.T) {
	h, mdb, mk, _ := newHandler(t)
	seedPost(t, mdb, "u4", "celeb-slug", "celeb-1", "published")
	mdb.celebrities["celeb-1"] = true

	body := jsonBody(map[string]any{"title": "New Title"})
	req := withChiParam(
		httptest.NewRequest(http.MethodPatch, "/posts/u4", body),
		"id", "u4",
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "celeb-1")
	rr := httptest.NewRecorder()
	h.UpdatePost(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	if len(mk.eventsOnTopic("feed.invalidate")) == 0 {
		t.Error("celebrity update must emit feed.invalidate")
	}
}

func TestUpdate_MissingAuthorHeader(t *testing.T) {
	h, _, _, _ := newHandler(t)
	body := jsonBody(map[string]any{"title": "x"})
	req := withChiParam(
		httptest.NewRequest(http.MethodPatch, "/posts/p1", body),
		"id", "p1",
	)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.UpdatePost(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing X-User-ID, got %d", rr.Code)
	}
}

// ─── Media Tests ──────────────────────────────────────────────────────────────

func TestMedia_UploadSuccess(t *testing.T) {
	h, _, _, mm := newHandler(t)
	body := strings.NewReader("fake image bytes")
	req := withChiParam(
		httptest.NewRequest(http.MethodPut, "/posts/p1/media", body),
		"id", "p1",
	)
	req.Header.Set("X-User-ID", "user-1")
	req.Header.Set("Content-Type", "image/jpeg")
	req.ContentLength = int64(len("fake image bytes"))
	rr := httptest.NewRecorder()
	h.UploadMedia(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp["url"] == "" {
		t.Error("expected URL in response")
	}
	if !strings.HasSuffix(resp["url"], ".jpg") {
		t.Errorf("expected .jpg URL, got %s", resp["url"])
	}
	if len(mm.uploads) != 1 {
		t.Errorf("expected 1 upload recorded, got %d", len(mm.uploads))
	}
}

func TestMedia_URLContainsAuthorAndPostID(t *testing.T) {
	h, _, _, _ := newHandler(t)
	body := strings.NewReader("data")
	req := withChiParam(
		httptest.NewRequest(http.MethodPut, "/posts/mypost123/media", body),
		"id", "mypost123",
	)
	req.Header.Set("X-User-ID", "author-abc")
	req.Header.Set("Content-Type", "image/png")
	req.ContentLength = 4
	rr := httptest.NewRecorder()
	h.UploadMedia(rr, req)

	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	url := resp["url"]
	if !strings.Contains(url, "author-abc") {
		t.Errorf("URL should contain authorID, got: %s", url)
	}
	if !strings.Contains(url, "mypost123") {
		t.Errorf("URL should contain postID, got: %s", url)
	}
}

func TestMedia_S3Error(t *testing.T) {
	h, _, _, mm := newHandler(t)
	mm.uploadErr = errMediaFail
	body := strings.NewReader("data")
	req := withChiParam(
		httptest.NewRequest(http.MethodPut, "/posts/p1/media", body),
		"id", "p1",
	)
	req.Header.Set("X-User-ID", "user-1")
	req.Header.Set("Content-Type", "image/png")
	rr := httptest.NewRecorder()
	h.UploadMedia(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on S3 failure, got %d", rr.Code)
	}
}

func TestMedia_MissingAuthorHeader(t *testing.T) {
	h, _, _, _ := newHandler(t)
	body := strings.NewReader("data")
	req := withChiParam(
		httptest.NewRequest(http.MethodPut, "/posts/p1/media", body),
		"id", "p1",
	)
	req.Header.Set("Content-Type", "image/png")
	rr := httptest.NewRecorder()
	h.UploadMedia(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing X-User-ID, got %d", rr.Code)
	}
}

var errMediaFail = errorString("garage s3 unavailable")

type errorString string

func (e errorString) Error() string { return string(e) }
