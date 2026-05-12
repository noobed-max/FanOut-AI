package handler_test

import (
	"context"
	"errors"

	"analytics-service/internal/db"
)

// ─── Mock Cache Store ─────────────────────────────────────────────────────────

type mockCache struct {
	viewCounts    map[string]int64
	uniqueCounts  map[string]int64
	globalScores  map[string]float64

	incrErr        error
	trackErr       error
	globalScoreErr error
	pingErr        error
}

func newMockCache() *mockCache {
	return &mockCache{
		viewCounts:   make(map[string]int64),
		uniqueCounts: make(map[string]int64),
		globalScores: make(map[string]float64),
	}
}

func (m *mockCache) IncrViewCount(_ context.Context, postID string) error {
	if m.incrErr != nil {
		return m.incrErr
	}
	m.viewCounts[postID]++
	return nil
}

func (m *mockCache) GetViewCount(_ context.Context, postID string) (int64, error) {
	return m.viewCounts[postID], nil
}

func (m *mockCache) TrackUniqueVisitor(_ context.Context, postID, _ string) error {
	if m.trackErr != nil {
		return m.trackErr
	}
	m.uniqueCounts[postID]++
	return nil
}

func (m *mockCache) UniqueVisitorCount(_ context.Context, postID string) (int64, error) {
	return m.uniqueCounts[postID], nil
}

func (m *mockCache) IncrGlobalFeedScore(_ context.Context, postID string) error {
	if m.globalScoreErr != nil {
		return m.globalScoreErr
	}
	m.globalScores[postID]++
	return nil
}

func (m *mockCache) Ping(_ context.Context) error { return m.pingErr }

// ─── Mock DB Store ────────────────────────────────────────────────────────────

type mockDB struct {
	postStats        map[string]*db.PostStat
	trendingHashtags []db.TrendingHashtag
	viewIncrements   map[string]int
	hashtagIncrements map[string]int

	pingErr     error
	postStatErr error
	trendingErr error
}

func newMockDB() *mockDB {
	return &mockDB{
		postStats:         make(map[string]*db.PostStat),
		viewIncrements:    make(map[string]int),
		hashtagIncrements: make(map[string]int),
	}
}

func (m *mockDB) IncrPostViewCount(_ context.Context, postID string) error {
	m.viewIncrements[postID]++
	return nil
}

func (m *mockDB) IncrHashtagCounts(_ context.Context, names []string) error {
	for _, n := range names {
		m.hashtagIncrements[n]++
	}
	return nil
}

func (m *mockDB) GetPostStat(_ context.Context, postID string) (*db.PostStat, error) {
	if m.postStatErr != nil {
		return nil, m.postStatErr
	}
	st, ok := m.postStats[postID]
	if !ok {
		return nil, errors.New("not found")
	}
	return st, nil
}

func (m *mockDB) GetTrendingHashtags(_ context.Context, limit int) ([]db.TrendingHashtag, error) {
	if m.trendingErr != nil {
		return nil, m.trendingErr
	}
	if len(m.trendingHashtags) > limit {
		return m.trendingHashtags[:limit], nil
	}
	return m.trendingHashtags, nil
}

func (m *mockDB) RefreshMatViews(_ context.Context) error { return nil }
func (m *mockDB) Ping(_ context.Context) error            { return m.pingErr }

// Compile-time interface guards
var _ interface {
	IncrViewCount(context.Context, string) error
	GetViewCount(context.Context, string) (int64, error)
	TrackUniqueVisitor(context.Context, string, string) error
	UniqueVisitorCount(context.Context, string) (int64, error)
	IncrGlobalFeedScore(context.Context, string) error
	Ping(context.Context) error
} = (*mockCache)(nil)

var _ interface {
	IncrPostViewCount(context.Context, string) error
	IncrHashtagCounts(context.Context, []string) error
	GetPostStat(context.Context, string) (*db.PostStat, error)
	GetTrendingHashtags(context.Context, int) ([]db.TrendingHashtag, error)
	RefreshMatViews(context.Context) error
	Ping(context.Context) error
} = (*mockDB)(nil)
