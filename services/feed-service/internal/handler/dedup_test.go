package handler_test

import (
	"testing"

	"feed-service/internal/handler"
)

// ─── Dedup Utility Tests ──────────────────────────────────────────────────────

func TestDedup_PreservesOrder(t *testing.T) {
	input := []string{"a", "b", "c", "d"}
	got := handler.TestDedup(input)
	for i, v := range input {
		if got[i] != v {
			t.Errorf("order broken at [%d]: got %q want %q", i, got[i], v)
		}
	}
}

func TestDedup_RemovesDuplicates(t *testing.T) {
	input := []string{"a", "b", "a", "c", "b", "d"}
	got := handler.TestDedup(input)
	expected := []string{"a", "b", "c", "d"}
	if len(got) != len(expected) {
		t.Fatalf("expected %d unique items, got %d: %v", len(expected), len(got), got)
	}
	for i, v := range expected {
		if got[i] != v {
			t.Errorf("[%d] got %q want %q", i, got[i], v)
		}
	}
}

func TestDedup_EmptyInput(t *testing.T) {
	got := handler.TestDedup(nil)
	if len(got) != 0 {
		t.Errorf("expected empty slice, got %v", got)
	}
}

func TestDedup_AllDuplicates(t *testing.T) {
	input := []string{"x", "x", "x", "x"}
	got := handler.TestDedup(input)
	if len(got) != 1 || got[0] != "x" {
		t.Errorf("expected [x], got %v", got)
	}
}

func TestDedup_SingleItem(t *testing.T) {
	got := handler.TestDedup([]string{"only"})
	if len(got) != 1 || got[0] != "only" {
		t.Errorf("expected [only], got %v", got)
	}
}
