package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"post-service/internal/db"
	"post-service/internal/handler"
	"post-service/internal/kafka"
	"post-service/internal/model"
	"post-service/internal/s3"

	"github.com/go-chi/chi/v5"
)

// ─── Mock DB ──────────────────────────────────────────────────────────────────

type mockDB struct {
	posts       map[string]*model.Post
	postsBySlug map[string]*model.Post
	hashtags    map[string][]string
	celebrities map[string]bool
	pingErr     error
	createErr   error
	updateErr   error
	deleteErr   error
}

func newMockDB() *mockDB {
	return &mockDB{
		posts:       make(map[string]*model.Post),
		postsBySlug: make(map[string]*model.Post),
		hashtags:    make(map[string][]string),
		celebrities: make(map[string]bool),
	}
}

func (m *mockDB) CreatePost(_ context.Context, p db.CreatePostParams) (*model.Post, error) {
	if m.createErr != nil {
		return nil, m.createErr
	}
	post := &model.Post{
		ID: "post-" + p.Slug, AuthorID: p.AuthorID, Title: p.Title,
		Slug: p.Slug, Excerpt: p.Excerpt, Content: p.Content,
		ContentText: p.ContentText, Status: p.Status,
		PublishedAt: p.PublishedAt, ViewCount: 0,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	m.posts[post.ID] = post
	m.postsBySlug[post.Slug] = post
	return post, nil
}

func (m *mockDB) GetPostBySlug(_ context.Context, slug string) (*model.Post, error) {
	p, ok := m.postsBySlug[slug]
	if !ok || p.Status == "deleted" {
		return nil, db.ErrNotFound
	}
	return p, nil
}

func (m *mockDB) GetPostByID(_ context.Context, id string) (*model.Post, error) {
	p, ok := m.posts[id]
	if !ok || p.Status == "deleted" {
		return nil, db.ErrNotFound
	}
	return p, nil
}

func (m *mockDB) UpdatePost(_ context.Context, id, authorID string, p db.UpdatePostParams) (*model.Post, error) {
	if m.updateErr != nil {
		return nil, m.updateErr
	}
	post, ok := m.posts[id]
	if !ok || post.AuthorID != authorID || post.Status == "deleted" {
		return nil, db.ErrNotFound
	}
	if p.Title != nil {
		post.Title = *p.Title
	}
	if p.Status != nil {
		post.Status = *p.Status
	}
	post.UpdatedAt = time.Now()
	return post, nil
}

func (m *mockDB) SoftDeletePost(_ context.Context, id, authorID string) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	post, ok := m.posts[id]
	if !ok || post.AuthorID != authorID || post.Status == "deleted" {
		return db.ErrNotFound
	}
	post.Status = "deleted"
	return nil
}

func (m *mockDB) UpsertHashtags(_ context.Context, postID string, names []string) error {
	m.hashtags[postID] = names
	return nil
}

func (m *mockDB) GetHashtagsByPostID(_ context.Context, postID string) ([]string, error) {
	return m.hashtags[postID], nil
}

func (m *mockDB) IsAuthorCelebrity(_ context.Context, authorID string) (bool, error) {
	return m.celebrities[authorID], nil
}

func (m *mockDB) Ping(_ context.Context) error { return m.pingErr }

// ─── Mock Kafka ───────────────────────────────────────────────────────────────

type mockKafka struct {
	published  []struct{ Topic string; Event kafka.PostEvent }
	publishErr error
}

func newMockKafka() *mockKafka { return &mockKafka{} }

func (m *mockKafka) Publish(_ context.Context, topic string, event kafka.PostEvent) error {
	if m.publishErr != nil {
		return m.publishErr
	}
	m.published = append(m.published, struct{ Topic string; Event kafka.PostEvent }{topic, event})
	return nil
}

func (m *mockKafka) Close() {}

func (m *mockKafka) eventsOnTopic(topic string) []kafka.PostEvent {
	var out []kafka.PostEvent
	for _, msg := range m.published {
		if msg.Topic == topic {
			out = append(out, msg.Event)
		}
	}
	return out
}

// ─── Mock S3 ─────────────────────────────────────────────────────────────────

type mockMedia struct {
	uploads   []string
	uploadErr error
	pingErr   error
}

func newMockMedia() *mockMedia { return &mockMedia{} }

func (m *mockMedia) Upload(_ context.Context, key string, _ io.Reader, _ string, _ int64) (string, error) {
	if m.uploadErr != nil {
		return "", m.uploadErr
	}
	url := "http://10.128.0.14:3900/media-uploads/" + key
	m.uploads = append(m.uploads, key)
	return url, nil
}

func (m *mockMedia) Ping(_ context.Context) error { return m.pingErr }

// Compile-time interface guards
var _ db.Store = (*mockDB)(nil)
var _ kafka.Producer = (*mockKafka)(nil)
var _ s3.MediaStore = (*mockMedia)(nil)

// ─── Helpers ──────────────────────────────────────────────────────────────────

func newHandler(t *testing.T) (*handler.Handler, *mockDB, *mockKafka, *mockMedia) {
	t.Helper()
	mdb := newMockDB()
	mk := newMockKafka()
	mm := newMockMedia()
	return &handler.Handler{DB: mdb, Kafka: mk, Media: mm, Bucket: "media-uploads"}, mdb, mk, mm
}

func jsonBody(v any) *bytes.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

func withChiParam(r *http.Request, key, val string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add(key, val)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

func decodeMap(t *testing.T, rr *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.NewDecoder(rr.Body).Decode(&m); err != nil {
		t.Fatalf("decode response: %v — body: %s", err, rr.Body.String())
	}
	return m
}

// tiptapDoc creates a minimal valid Tiptap JSON document.
func tiptapDoc(text string) map[string]interface{} {
	return map[string]interface{}{
		"type": "doc",
		"content": []interface{}{
			map[string]interface{}{
				"type": "paragraph",
				"content": []interface{}{
					map[string]interface{}{"type": "text", "text": text},
				},
			},
		},
	}
}
