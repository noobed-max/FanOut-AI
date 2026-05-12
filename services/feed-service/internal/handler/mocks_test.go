package handler_test

import (
	"context"
	"errors"
	"sort"

	"feed-service/internal/cache"
	"feed-service/internal/db"
	"feed-service/internal/model"
)

// ─── Mock Cache ───────────────────────────────────────────────────────────────

type mockCache struct {
	// personalFeed: userID → sorted slice of (score, postID)
	personalFeed map[string][]zEntry
	// authorPosts: authorID → sorted slice
	authorPosts map[string][]zEntry
	// globalFeed sorted slice
	globalFeed []zEntry
	// postMeta: postID → PostMeta
	postMeta map[string]model.PostMeta
	// celebrities: authorID → bool
	celebrities map[string]bool
	// celebFollows: userID → []authorID
	celebFollows map[string][]string

	pingErr error
	setMetaErr error
}

type zEntry struct {
	score  float64
	member string
}

func newMockCache() *mockCache {
	return &mockCache{
		personalFeed: make(map[string][]zEntry),
		authorPosts:  make(map[string][]zEntry),
		postMeta:     make(map[string]model.PostMeta),
		celebrities:  make(map[string]bool),
		celebFollows: make(map[string][]string),
	}
}

func (m *mockCache) GetPersonalFeed(_ context.Context, userID string, cursorTS int64, limit int) ([]string, error) {
	entries := m.personalFeed[userID]
	// Sort descending by score
	sort.Slice(entries, func(i, j int) bool { return entries[i].score > entries[j].score })
	var out []string
	for _, e := range entries {
		if e.score < float64(cursorTS) { // strict < excludes the cursor entry itself
			out = append(out, e.member)
		}
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}


func (m *mockCache) AddToFeed(_ context.Context, userID, postID string, score float64) error {
	m.personalFeed[userID] = append(m.personalFeed[userID], zEntry{score, postID})
	// Trim to 800
	if len(m.personalFeed[userID]) > 800 {
		sort.Slice(m.personalFeed[userID], func(i, j int) bool {
			return m.personalFeed[userID][i].score > m.personalFeed[userID][j].score
		})
		m.personalFeed[userID] = m.personalFeed[userID][:800]
	}
	return nil
}

func (m *mockCache) GetCelebFollows(_ context.Context, userID string) ([]string, error) {
	return m.celebFollows[userID], nil
}

func (m *mockCache) GetAuthorPosts(_ context.Context, authorID string, cursorTS int64, limit int) ([]string, error) {
	entries := m.authorPosts[authorID]
	sort.Slice(entries, func(i, j int) bool { return entries[i].score > entries[j].score })
	var out []string
	for _, e := range entries {
		if e.score < float64(cursorTS) {
			out = append(out, e.member)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *mockCache) AddToAuthorPosts(_ context.Context, authorID, postID string, score float64) error {
	m.authorPosts[authorID] = append(m.authorPosts[authorID], zEntry{score, postID})
	return nil
}

func (m *mockCache) GetGlobalFeed(_ context.Context, cursorTS int64, limit int) ([]string, error) {
	entries := m.globalFeed
	sort.Slice(entries, func(i, j int) bool { return entries[i].score > entries[j].score })
	var out []string
	for _, e := range entries {
		if e.score < float64(cursorTS) {
			out = append(out, e.member)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *mockCache) HydratePosts(_ context.Context, ids []string) ([]model.PostMeta, []string) {
	var found []model.PostMeta
	var misses []string
	for _, id := range ids {
		if pm, ok := m.postMeta[id]; ok {
			found = append(found, pm)
		} else {
			misses = append(misses, id)
		}
	}
	return found, misses
}

func (m *mockCache) SetPostMeta(_ context.Context, meta model.PostMeta) error {
	if m.setMetaErr != nil {
		return m.setMetaErr
	}
	m.postMeta[meta.PostID] = meta
	return nil
}

func (m *mockCache) IsCelebrity(_ context.Context, authorID string) bool {
	return m.celebrities[authorID]
}

func (m *mockCache) Ping(_ context.Context) error { return m.pingErr }

// ─── Mock DB ──────────────────────────────────────────────────────────────────

type mockDB struct {
	followers  map[string][]string    // authorID → []followerID
	postMeta   map[string]model.PostMeta
	feedEntries map[string][]db.FeedEntry // userID → entries

	pingErr error
	fetchErr error
}

func newMockDB() *mockDB {
	return &mockDB{
		followers:   make(map[string][]string),
		postMeta:    make(map[string]model.PostMeta),
		feedEntries: make(map[string][]db.FeedEntry),
	}
}

func (m *mockDB) GetFollowerIDs(_ context.Context, authorID string) ([]string, error) {
	return m.followers[authorID], nil
}

func (m *mockDB) FetchPostMeta(_ context.Context, postIDs []string) ([]model.PostMeta, error) {
	if m.fetchErr != nil {
		return nil, m.fetchErr
	}
	var out []model.PostMeta
	for _, id := range postIDs {
		if pm, ok := m.postMeta[id]; ok {
			out = append(out, pm)
		}
	}
	return out, nil
}

func (m *mockDB) ReconstructFeed(_ context.Context, userID string) ([]db.FeedEntry, error) {
	return m.feedEntries[userID], nil
}

func (m *mockDB) Ping(_ context.Context) error { return m.pingErr }

// Compile-time interface guards
var _ cache.Store = (*mockCache)(nil)
var _ db.Store = (*mockDB)(nil)

// Keep errors imported
var _ = errors.New
