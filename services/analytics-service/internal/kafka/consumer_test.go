package kafka_test

import (
	"context"
	"encoding/json"
	"testing"

	"analytics-service/internal/kafka"
)

// ─── Lightweight mocks ─────────────────────────────────────────────────────────

type mockCache struct {
	viewCounts   map[string]int64
	uniqueCounts map[string]int64
	globalScores map[string]float64
}

func newMockCache() *mockCache {
	return &mockCache{
		viewCounts:   make(map[string]int64),
		uniqueCounts: make(map[string]int64),
		globalScores: make(map[string]float64),
	}
}

func (m *mockCache) IncrViewCount(_ context.Context, postID string) error {
	m.viewCounts[postID]++
	return nil
}
func (m *mockCache) GetViewCount(_ context.Context, postID string) (int64, error) {
	return m.viewCounts[postID], nil
}
func (m *mockCache) TrackUniqueVisitor(_ context.Context, postID, _ string) error {
	m.uniqueCounts[postID]++
	return nil
}
func (m *mockCache) UniqueVisitorCount(_ context.Context, postID string) (int64, error) {
	return m.uniqueCounts[postID], nil
}
func (m *mockCache) IncrGlobalFeedScore(_ context.Context, postID string) error {
	m.globalScores[postID]++
	return nil
}
func (m *mockCache) Ping(_ context.Context) error { return nil }

type mockDB struct {
	viewIncrements    map[string]int
	hashtagIncrements map[string]int
}

func newMockDB() *mockDB {
	return &mockDB{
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
func (m *mockDB) Ping(_ context.Context) error { return nil }

// ─── ViewedEvent processor tests ─────────────────────────────────────────────

func TestProcessViewed_AllFourSideEffects(t *testing.T) {
	mc := newMockCache()
	md := newMockDB()
	proc := kafka.NewViewedProcessor(mc, md)

	evt := kafka.ViewedEvent{PostID: "p1", UserID: "u1", PublishedAt: 1234567890.0}
	if err := proc.ProcessViewed(context.Background(), evt); err != nil {
		t.Fatalf("ProcessViewed error: %v", err)
	}

	if mc.viewCounts["p1"] != 1 {
		t.Errorf("expected view count 1, got %d", mc.viewCounts["p1"])
	}
	if mc.uniqueCounts["p1"] != 1 {
		t.Errorf("expected unique count 1, got %d", mc.uniqueCounts["p1"])
	}
	if mc.globalScores["p1"] != 1 {
		t.Errorf("expected global score 1, got %v", mc.globalScores["p1"])
	}
	if md.viewIncrements["p1"] != 1 {
		t.Errorf("expected db view increment 1, got %d", md.viewIncrements["p1"])
	}
}

func TestProcessViewed_MultipleEvents_AccumulatesCounters(t *testing.T) {
	mc := newMockCache()
	md := newMockDB()
	proc := kafka.NewViewedProcessor(mc, md)
	ctx := context.Background()

	// Same post viewed 5 times by different users
	for i := 0; i < 5; i++ {
		evt := kafka.ViewedEvent{PostID: "p2", UserID: "user-" + string(rune('a'+i))}
		proc.ProcessViewed(ctx, evt) //nolint:errcheck
	}

	if mc.viewCounts["p2"] != 5 {
		t.Errorf("expected 5 view increments, got %d", mc.viewCounts["p2"])
	}
	if md.viewIncrements["p2"] != 5 {
		t.Errorf("expected 5 db increments, got %d", md.viewIncrements["p2"])
	}
}

func TestProcessViewed_DifferentPosts_Independent(t *testing.T) {
	mc := newMockCache()
	md := newMockDB()
	proc := kafka.NewViewedProcessor(mc, md)
	ctx := context.Background()

	proc.ProcessViewed(ctx, kafka.ViewedEvent{PostID: "postA", UserID: "u1"}) //nolint:errcheck
	proc.ProcessViewed(ctx, kafka.ViewedEvent{PostID: "postB", UserID: "u2"}) //nolint:errcheck

	if mc.viewCounts["postA"] != 1 || mc.viewCounts["postB"] != 1 {
		t.Error("independent posts should have independent counters")
	}
}

func TestProcessViewed_JSONRoundTrip(t *testing.T) {
	evt := kafka.ViewedEvent{PostID: "json-test", UserID: "json-user", PublishedAt: 999.0}
	b, err := json.Marshal(evt)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded kafka.ViewedEvent
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.PostID != evt.PostID || decoded.UserID != evt.UserID {
		t.Errorf("round-trip mismatch: %+v", decoded)
	}
}

// ─── PublishedEvent processor tests ──────────────────────────────────────────

func TestProcessPublished_IncrementsHashtags(t *testing.T) {
	md := newMockDB()
	proc := kafka.NewPublishedProcessor(md)

	evt := kafka.PublishedEvent{PostID: "px", AuthorID: "a1", Hashtags: []string{"go", "kafka"}}
	if err := proc.ProcessPublished(context.Background(), evt); err != nil {
		t.Fatalf("ProcessPublished error: %v", err)
	}

	if md.hashtagIncrements["go"] != 1 {
		t.Errorf("expected 'go' count 1, got %d", md.hashtagIncrements["go"])
	}
	if md.hashtagIncrements["kafka"] != 1 {
		t.Errorf("expected 'kafka' count 1, got %d", md.hashtagIncrements["kafka"])
	}
}

func TestProcessPublished_EmptyHashtags_NoOp(t *testing.T) {
	md := newMockDB()
	proc := kafka.NewPublishedProcessor(md)

	evt := kafka.PublishedEvent{PostID: "py", AuthorID: "a2", Hashtags: nil}
	if err := proc.ProcessPublished(context.Background(), evt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(md.hashtagIncrements) != 0 {
		t.Errorf("expected no DB writes for empty hashtags, got %v", md.hashtagIncrements)
	}
}

func TestProcessPublished_MultipleEventsAccumulate(t *testing.T) {
	md := newMockDB()
	proc := kafka.NewPublishedProcessor(md)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		proc.ProcessPublished(ctx, kafka.PublishedEvent{ //nolint:errcheck
			PostID: "pz" + string(rune('0'+i)),
			Hashtags: []string{"golang"},
		})
	}

	if md.hashtagIncrements["golang"] != 3 {
		t.Errorf("expected golang count 3, got %d", md.hashtagIncrements["golang"])
	}
}

func TestProcessPublished_JSONRoundTrip(t *testing.T) {
	evt := kafka.PublishedEvent{
		PostID: "j1", AuthorID: "auth1", Hashtags: []string{"a", "b"},
	}
	b, _ := json.Marshal(evt)
	var decoded kafka.PublishedEvent
	json.Unmarshal(b, &decoded)
	if len(decoded.Hashtags) != 2 {
		t.Errorf("expected 2 hashtags after round-trip, got %d", len(decoded.Hashtags))
	}
}
