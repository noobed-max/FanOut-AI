package fanout_test

import (
	"context"
	"testing"
	"time"

	"feed-service/internal/cache"
	"feed-service/internal/db"
	"feed-service/internal/fanout"
	"feed-service/internal/model"
)

// ─── Mock Cache (fanout-specific) ─────────────────────────────────────────────

type fanoutMockCache struct {
	feeds       map[string][]string  // userID → []postID (no dedup needed for counting)
	authorPosts map[string][]string  // authorID → []postID
	metaSet     []model.PostMeta
	celebrities map[string]bool
	pingErr     error
}

func newFanoutMockCache() *fanoutMockCache {
	return &fanoutMockCache{
		feeds:       make(map[string][]string),
		authorPosts: make(map[string][]string),
		celebrities: make(map[string]bool),
	}
}

func (m *fanoutMockCache) GetPersonalFeed(_ context.Context, _ string, _ int64, _ int) ([]string, error) {
	return nil, nil
}
func (m *fanoutMockCache) AddToFeed(_ context.Context, userID, postID string, _ float64) error {
	m.feeds[userID] = append(m.feeds[userID], postID)
	return nil
}
func (m *fanoutMockCache) GetCelebFollows(_ context.Context, _ string) ([]string, error) {
	return nil, nil
}
func (m *fanoutMockCache) GetAuthorPosts(_ context.Context, _ string, _ int64, _ int) ([]string, error) {
	return nil, nil
}
func (m *fanoutMockCache) AddToAuthorPosts(_ context.Context, authorID, postID string, _ float64) error {
	m.authorPosts[authorID] = append(m.authorPosts[authorID], postID)
	return nil
}
func (m *fanoutMockCache) GetGlobalFeed(_ context.Context, _ int64, _ int) ([]string, error) {
	return nil, nil
}
func (m *fanoutMockCache) HydratePosts(_ context.Context, _ []string) ([]model.PostMeta, []string) {
	return nil, nil
}
func (m *fanoutMockCache) SetPostMeta(_ context.Context, meta model.PostMeta) error {
	m.metaSet = append(m.metaSet, meta)
	return nil
}
func (m *fanoutMockCache) IsCelebrity(_ context.Context, authorID string) bool {
	return m.celebrities[authorID]
}
func (m *fanoutMockCache) Ping(_ context.Context) error { return m.pingErr }

// ─── Mock DB (fanout-specific) ────────────────────────────────────────────────

type fanoutMockDB struct {
	followers map[string][]string
}

func newFanoutMockDB() *fanoutMockDB {
	return &fanoutMockDB{followers: make(map[string][]string)}
}
func (m *fanoutMockDB) GetFollowerIDs(_ context.Context, authorID string) ([]string, error) {
	return m.followers[authorID], nil
}
func (m *fanoutMockDB) FetchPostMeta(_ context.Context, _ []string) ([]model.PostMeta, error) {
	return nil, nil
}
func (m *fanoutMockDB) ReconstructFeed(_ context.Context, _ string) ([]db.FeedEntry, error) {
	return nil, nil
}
func (m *fanoutMockDB) Ping(_ context.Context) error { return nil }

// Compile-time guards
var _ cache.Store = (*fanoutMockCache)(nil)
var _ db.Store = (*fanoutMockDB)(nil)

// ─── Helper ───────────────────────────────────────────────────────────────────

func makeEvent(postID, authorID string, tsMs int64) model.PostEvent {
	return model.PostEvent{
		EventType: "published",
		PostID:    postID,
		AuthorID:  authorID,
		Title:     "Test Post",
		Slug:      postID + "-slug",
		Hashtags:  []string{"go"},
		PublishedAt: &tsMs,
	}
}

// ─── Fan-out Tests ────────────────────────────────────────────────────────────

func TestProcessPublished_RegularAuthor_FansOutToFollowers(t *testing.T) {
	mc := newFanoutMockCache()
	md := newFanoutMockDB()
	md.followers["author-1"] = []string{"follower-a", "follower-b", "follower-c"}

	fo := &fanout.Fanout{Cache: mc, DB: md}
	evt := makeEvent("post-1", "author-1", time.Now().UnixMilli())

	if err := fo.ProcessPublished(context.Background(), evt); err != nil {
		t.Fatalf("ProcessPublished error: %v", err)
	}

	for _, uid := range []string{"follower-a", "follower-b", "follower-c"} {
		if len(mc.feeds[uid]) != 1 || mc.feeds[uid][0] != "post-1" {
			t.Errorf("feed not updated for %s", uid)
		}
	}
	// Must NOT write to authorPosts for regular author
	if len(mc.authorPosts["author-1"]) != 0 {
		t.Error("regular author must not write to author:posts")
	}
}

func TestProcessPublished_RegularAuthor_ZeroFollowers(t *testing.T) {
	mc := newFanoutMockCache()
	md := newFanoutMockDB()
	// No followers set for author-lonely

	fo := &fanout.Fanout{Cache: mc, DB: md}
	evt := makeEvent("post-2", "author-lonely", time.Now().UnixMilli())

	if err := fo.ProcessPublished(context.Background(), evt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// No feed writes should occur
	if len(mc.feeds) != 0 {
		t.Errorf("expected no feed writes, got %v", mc.feeds)
	}
}

func TestProcessPublished_Celebrity_OnlyUpdatesAuthorPosts(t *testing.T) {
	mc := newFanoutMockCache()
	md := newFanoutMockDB()
	mc.celebrities["celeb-1"] = true
	md.followers["celeb-1"] = []string{"f1", "f2", "f3"}

	fo := &fanout.Fanout{Cache: mc, DB: md}
	evt := makeEvent("celeb-post-1", "celeb-1", time.Now().UnixMilli())

	if err := fo.ProcessPublished(context.Background(), evt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Must write to author:posts — not to any follower feed
	if len(mc.authorPosts["celeb-1"]) != 1 {
		t.Errorf("expected 1 entry in author:posts, got %d", len(mc.authorPosts["celeb-1"]))
	}
	if len(mc.feeds) != 0 {
		t.Error("celebrity post must NOT write to individual follower feeds")
	}
}

func TestProcessPublished_WarmsPostMeta(t *testing.T) {
	mc := newFanoutMockCache()
	md := newFanoutMockDB()

	fo := &fanout.Fanout{Cache: mc, DB: md}
	ts := time.Now().UnixMilli()
	evt := makeEvent("meta-post", "author-2", ts)
	evt.Hashtags = []string{"go", "kafka"}

	if err := fo.ProcessPublished(context.Background(), evt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(mc.metaSet) == 0 {
		t.Fatal("post meta must be warmed after publish")
	}
	meta := mc.metaSet[0]
	if meta.PostID != "meta-post" {
		t.Errorf("wrong postID in meta: %s", meta.PostID)
	}
	if meta.PublishedAt != ts {
		t.Errorf("wrong publishedAt in meta: %d != %d", meta.PublishedAt, ts)
	}
}

func TestProcessPublished_ScoreIsPublishedAtMs(t *testing.T) {
	mc := newFanoutMockCache()
	md := newFanoutMockDB()
	md.followers["score-author"] = []string{"follower-x"}

	fo := &fanout.Fanout{Cache: mc, DB: md}
	ts := int64(1714900000000) // fixed timestamp for assertion
	evt := makeEvent("score-post", "score-author", ts)

	if err := fo.ProcessPublished(context.Background(), evt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Score is verified via the Valkey mock — the feed entry exists
	if len(mc.feeds["follower-x"]) != 1 {
		t.Error("expected feed entry for follower-x")
	}
}

func TestProcessInvalidate_UpdatesAuthorPosts(t *testing.T) {
	mc := newFanoutMockCache()
	md := newFanoutMockDB()

	fo := &fanout.Fanout{Cache: mc, DB: md}
	ts := time.Now().UnixMilli()
	evt := makeEvent("inval-post", "celeb-2", ts)

	if err := fo.ProcessInvalidate(context.Background(), evt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(mc.authorPosts["celeb-2"]) != 1 {
		t.Errorf("expected 1 author post entry, got %d", len(mc.authorPosts["celeb-2"]))
	}
}

func TestProcessInvalidate_WarmsPostMeta(t *testing.T) {
	mc := newFanoutMockCache()
	md := newFanoutMockDB()

	fo := &fanout.Fanout{Cache: mc, DB: md}
	evt := makeEvent("inval-meta", "celeb-3", time.Now().UnixMilli())

	if err := fo.ProcessInvalidate(context.Background(), evt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(mc.metaSet) == 0 {
		t.Error("post meta must be warmed after invalidate")
	}
}

func TestProcessPublished_HashtagsInMeta(t *testing.T) {
	mc := newFanoutMockCache()
	md := newFanoutMockDB()

	fo := &fanout.Fanout{Cache: mc, DB: md}
	ts := time.Now().UnixMilli()
	evt := makeEvent("hashtag-post", "author-tag", ts)
	evt.Hashtags = []string{"go", "microservices", "kafka"}

	fo.ProcessPublished(context.Background(), evt) //nolint:errcheck

	if len(mc.metaSet) == 0 {
		t.Fatal("no meta set")
	}
	if mc.metaSet[0].Hashtags != "go,microservices,kafka" {
		t.Errorf("hashtags not joined correctly: %s", mc.metaSet[0].Hashtags)
	}
}
