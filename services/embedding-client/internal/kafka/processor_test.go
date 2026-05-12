package kafka_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"embedding-client/internal/kafka"
	"embedding-client/internal/milvus"
)

// ─── Mock embed ───────────────────────────────────────────────────────────────

type mockEmbed struct {
	vec     []float32
	err     error
	called  int
	lastText string
}

func (m *mockEmbed) Embed(_ context.Context, text string) ([]float32, error) {
	m.called++
	m.lastText = text
	return m.vec, m.err
}

func (m *mockEmbed) CurrentEndpoint() string { return "" }

// ─── Mock Milvus writer ───────────────────────────────────────────────────────

type mockMilvus struct {
	upserted []milvus.PostVector
	err      error
	pingErr  error
}

func (m *mockMilvus) UpsertVector(_ context.Context, pv milvus.PostVector) error {
	if m.err != nil {
		return m.err
	}
	m.upserted = append(m.upserted, pv)
	return nil
}

func (m *mockMilvus) Ping(_ context.Context) error { return m.pingErr }

// ─── Test vectors ─────────────────────────────────────────────────────────────

func testVec() []float32 {
	v := make([]float32, 384)
	for i := range v {
		v[i] = float32(i+1) / 384.0
	}
	return v
}

// ─── PublishedProcessor tests ─────────────────────────────────────────────────

func TestProcessPublished_EmbedAndUpsert(t *testing.T) {
	me := &mockEmbed{vec: testVec()}
	mm := &mockMilvus{}
	proc := kafka.NewPublishedProcessor(me, mm)

	evt := kafka.PostEvent{
		PostID:      "post-1",
		AuthorID:    "author-1",
		ContentText: "Introduction to Kafka and Go microservices",
		PublishedAt: 1234567890,
	}
	if err := proc.ProcessPublished(context.Background(), evt); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if me.called != 1 {
		t.Errorf("expected Embed called once, got %d", me.called)
	}
	if len(mm.upserted) != 1 {
		t.Fatalf("expected 1 upsert, got %d", len(mm.upserted))
	}
	pv := mm.upserted[0]
	if pv.PostID != "post-1" {
		t.Errorf("PostID mismatch: %s", pv.PostID)
	}
	if pv.AuthorID != "author-1" {
		t.Errorf("AuthorID mismatch: %s", pv.AuthorID)
	}
	if pv.PublishedAt != 1234567890 {
		t.Errorf("PublishedAt mismatch: %d", pv.PublishedAt)
	}
}

func TestProcessPublished_EmptyContent_Skipped(t *testing.T) {
	me := &mockEmbed{vec: testVec()}
	mm := &mockMilvus{}
	proc := kafka.NewPublishedProcessor(me, mm)

	evt := kafka.PostEvent{PostID: "p-empty", ContentText: ""}
	if err := proc.ProcessPublished(context.Background(), evt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if me.called != 0 {
		t.Error("Embed should not be called for empty content")
	}
	if len(mm.upserted) != 0 {
		t.Error("nothing should be upserted for empty content")
	}
}

func TestProcessPublished_TFIDFFallback_StillUpserts(t *testing.T) {
	// Embed returns a TF-IDF vector (non-nil) — upsert should still happen
	me := &mockEmbed{vec: testVec()} // simulates fallback returning a vector
	mm := &mockMilvus{}
	proc := kafka.NewPublishedProcessor(me, mm)

	if err := proc.ProcessPublished(context.Background(), kafka.PostEvent{
		PostID:      "p-fallback",
		ContentText: "content for fallback test",
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(mm.upserted) != 1 {
		t.Error("TF-IDF fallback vector should still be upserted to Milvus")
	}
}

func TestProcessPublished_EmbedError_ReturnsError(t *testing.T) {
	me := &mockEmbed{err: errors.New("colab timeout")}
	mm := &mockMilvus{}
	proc := kafka.NewPublishedProcessor(me, mm)

	err := proc.ProcessPublished(context.Background(), kafka.PostEvent{
		PostID: "p-err", ContentText: "content",
	})
	if err == nil {
		t.Error("expected error when embed fails")
	}
	if len(mm.upserted) != 0 {
		t.Error("no upsert should happen when embed fails")
	}
}

func TestProcessPublished_MilvusError_ReturnsError(t *testing.T) {
	me := &mockEmbed{vec: testVec()}
	mm := &mockMilvus{err: errors.New("milvus connection lost")}
	proc := kafka.NewPublishedProcessor(me, mm)

	err := proc.ProcessPublished(context.Background(), kafka.PostEvent{
		PostID: "p-milvus-err", ContentText: "content",
	})
	if err == nil {
		t.Error("expected error when Milvus upsert fails")
	}
}

func TestProcessPublished_JSONRoundTrip(t *testing.T) {
	orig := kafka.PostEvent{
		PostID:      "post-abc",
		AuthorID:    "author-xyz",
		ContentText: "JSON round-trip test content",
		PublishedAt: 9999999,
	}
	b, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded kafka.PostEvent
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.PostID != orig.PostID || decoded.ContentText != orig.ContentText {
		t.Errorf("round-trip mismatch: %+v", decoded)
	}
}

// ─── RequestedProcessor tests ─────────────────────────────────────────────────

func TestProcessRequested_CallsEmbed(t *testing.T) {
	me := &mockEmbed{vec: testVec()}
	proc := kafka.NewRequestedProcessor(me)

	req := kafka.EmbedRequest{RequestID: "req-1", Text: "search query text"}
	if err := proc.ProcessRequested(context.Background(), req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if me.called != 1 {
		t.Errorf("expected 1 embed call, got %d", me.called)
	}
	if me.lastText != "search query text" {
		t.Errorf("embed called with wrong text: %q", me.lastText)
	}
}

func TestProcessRequested_EmptyText_Skipped(t *testing.T) {
	me := &mockEmbed{vec: testVec()}
	proc := kafka.NewRequestedProcessor(me)

	if err := proc.ProcessRequested(context.Background(), kafka.EmbedRequest{
		RequestID: "req-empty", Text: "",
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if me.called != 0 {
		t.Error("Embed should not be called for empty text")
	}
}

func TestProcessRequested_EmbedError_ReturnsError(t *testing.T) {
	me := &mockEmbed{err: errors.New("embed down")}
	proc := kafka.NewRequestedProcessor(me)

	err := proc.ProcessRequested(context.Background(), kafka.EmbedRequest{
		RequestID: "req-err", Text: "some query",
	})
	if err == nil {
		t.Error("expected error when embed fails")
	}
}

func TestProcessRequested_JSONRoundTrip(t *testing.T) {
	orig := kafka.EmbedRequest{RequestID: "req-xyz", Text: "test query"}
	b, _ := json.Marshal(orig)
	var decoded kafka.EmbedRequest
	json.Unmarshal(b, &decoded)
	if decoded.RequestID != orig.RequestID || decoded.Text != orig.Text {
		t.Errorf("round-trip mismatch: %+v", decoded)
	}
}
