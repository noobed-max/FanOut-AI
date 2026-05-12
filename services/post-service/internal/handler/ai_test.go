package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"post-service/internal/hermes"
	"post-service/internal/handler"
)

// ─── Mock Session Cache ───────────────────────────────────────────────────────

type mockAICache struct {
	sessions     map[string]string
	systemPrompt string
	setErr       error
	getErr       error
}

func newMockAICache() *mockAICache {
	return &mockAICache{sessions: make(map[string]string)}
}

func (m *mockAICache) GetSession(_ context.Context, userID string) (string, error) {
	if m.getErr != nil {
		return "", m.getErr
	}
	if v, ok := m.sessions[userID]; ok {
		return v, nil
	}
	return "[]", nil
}

func (m *mockAICache) SetSession(_ context.Context, userID, json string) error {
	if m.setErr != nil {
		return m.setErr
	}
	m.sessions[userID] = json
	return nil
}

func (m *mockAICache) DelSession(_ context.Context, userID string) error {
	delete(m.sessions, userID)
	return nil
}

func (m *mockAICache) GetSystemPrompt(_ context.Context) (string, error) {
	return m.systemPrompt, nil
}

func (m *mockAICache) Ping(_ context.Context) error { return nil }

// ─── Mock Hermes Client ───────────────────────────────────────────────────────

type mockHermes struct {
	runID     string
	output    string
	startErr  error
	pollErr   error
	lastInput string
	lastHistory []hermes.ConversationTurn
}

func (m *mockHermes) StartRun(_ context.Context, input string, history []hermes.ConversationTurn) (string, error) {
	m.lastInput = input
	m.lastHistory = history
	return m.runID, m.startErr
}

func (m *mockHermes) PollRun(_ context.Context, _ string) (string, error) {
	return m.output, m.pollErr
}

// ─── Router helper ────────────────────────────────────────────────────────────

func aiRouter(h *handler.Handler) http.Handler {
	r := chi.NewRouter()
	r.Post("/ai/session/start", h.StartAISession)
	r.Delete("/ai/session", h.EndAISession)
	r.Post("/ai/generate", h.GenerateAI)
	return r
}

func doRequest(t *testing.T, router http.Handler, method, path string, body interface{}, userID string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != nil {
		b, _ := json.Marshal(body)
		req = httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	if userID != "" {
		req.Header.Set("X-User-ID", userID)
	}
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

// ─── StartAISession tests ─────────────────────────────────────────────────────

func TestStartAISession_OK(t *testing.T) {
	mc := newMockAICache()
	h := &handler.Handler{Cache: mc, Hermes: &mockHermes{runID: "x"}}
	rr := doRequest(t, aiRouter(h), http.MethodPost, "/ai/session/start", nil, "user-1")
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	if mc.sessions["user-1"] != "[]" {
		t.Errorf("expected empty session, got %q", mc.sessions["user-1"])
	}
}

func TestStartAISession_MissingUserID_401(t *testing.T) {
	h := &handler.Handler{Cache: newMockAICache()}
	rr := doRequest(t, aiRouter(h), http.MethodPost, "/ai/session/start", nil, "")
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}
}

// ─── EndAISession tests ───────────────────────────────────────────────────────

func TestEndAISession_OK(t *testing.T) {
	mc := newMockAICache()
	mc.sessions["user-1"] = `[{"role":"user","content":"hi"}]`
	h := &handler.Handler{Cache: mc}
	rr := doRequest(t, aiRouter(h), http.MethodDelete, "/ai/session", nil, "user-1")
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rr.Code)
	}
	if _, ok := mc.sessions["user-1"]; ok {
		t.Error("expected session to be deleted")
	}
}

// ─── GenerateAI tests ─────────────────────────────────────────────────────────

func TestGenerateAI_FirstMessage_PrependsSystemPrompt(t *testing.T) {
	mc := newMockAICache()
	mc.systemPrompt = "You are a docs assistant."
	mh := &mockHermes{runID: "run-1", output: "# README"}
	h := &handler.Handler{Cache: mc, Hermes: mh}

	doRequest(t, aiRouter(h), http.MethodPost, "/ai/generate",
		map[string]string{"input": "Write a README"}, "user-1")

	if mh.lastInput != "You are a docs assistant.\n\nWrite a README" {
		t.Errorf("expected system prompt prepended, got: %q", mh.lastInput)
	}
}

func TestGenerateAI_SubsequentMessage_NoSystemPrompt(t *testing.T) {
	mc := newMockAICache()
	mc.systemPrompt = "You are a docs assistant."
	// Pre-populate history (simulates second turn)
	history := `[{"role":"user","content":"first"},{"role":"assistant","content":"hi"}]`
	mc.sessions["user-2"] = history
	mh := &mockHermes{runID: "run-2", output: "second response"}
	h := &handler.Handler{Cache: mc, Hermes: mh}

	doRequest(t, aiRouter(h), http.MethodPost, "/ai/generate",
		map[string]string{"input": "second question"}, "user-2")

	if mh.lastInput != "second question" {
		t.Errorf("system prompt should NOT be prepended on 2nd turn, got: %q", mh.lastInput)
	}
}

func TestGenerateAI_HistoryUpdatedAfterSuccess(t *testing.T) {
	mc := newMockAICache()
	mh := &mockHermes{runID: "run-3", output: "the output"}
	h := &handler.Handler{Cache: mc, Hermes: mh}

	doRequest(t, aiRouter(h), http.MethodPost, "/ai/generate",
		map[string]string{"input": "my question"}, "user-3")

	// History should contain 2 turns: user + assistant
	var saved []hermes.ConversationTurn
	json.Unmarshal([]byte(mc.sessions["user-3"]), &saved)
	if len(saved) != 2 {
		t.Fatalf("expected 2 turns in history, got %d", len(saved))
	}
	if saved[0].Content != "my question" || saved[0].Role != "user" {
		t.Errorf("unexpected user turn: %+v", saved[0])
	}
	if saved[1].Content != "the output" || saved[1].Role != "assistant" {
		t.Errorf("unexpected assistant turn: %+v", saved[1])
	}
}

func TestGenerateAI_ReturnsOutput(t *testing.T) {
	mc := newMockAICache()
	mh := &mockHermes{runID: "run-4", output: "# Kafka Setup Guide\n..."}
	h := &handler.Handler{Cache: mc, Hermes: mh}

	rr := doRequest(t, aiRouter(h), http.MethodPost, "/ai/generate",
		map[string]string{"input": "write kafka guide"}, "user-4")

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp["output"] != "# Kafka Setup Guide\n..." {
		t.Errorf("unexpected output: %q", resp["output"])
	}
}

func TestGenerateAI_MissingUserID_401(t *testing.T) {
	h := &handler.Handler{Cache: newMockAICache()}
	rr := doRequest(t, aiRouter(h), http.MethodPost, "/ai/generate",
		map[string]string{"input": "test"}, "")
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}
}

func TestGenerateAI_EmptyInput_400(t *testing.T) {
	h := &handler.Handler{Cache: newMockAICache(), Hermes: &mockHermes{}}
	rr := doRequest(t, aiRouter(h), http.MethodPost, "/ai/generate",
		map[string]string{"input": ""}, "user-5")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

func TestGenerateAI_HermesStartFails_503(t *testing.T) {
	mc := newMockAICache()
	mh := &mockHermes{startErr: errors.New("hermes unreachable")}
	h := &handler.Handler{Cache: mc, Hermes: mh}

	rr := doRequest(t, aiRouter(h), http.MethodPost, "/ai/generate",
		map[string]string{"input": "test"}, "user-6")
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when hermes down, got %d", rr.Code)
	}
}

func TestGenerateAI_HermesPollFails_503(t *testing.T) {
	mc := newMockAICache()
	mh := &mockHermes{runID: "run-fail", pollErr: errors.New("timeout")}
	h := &handler.Handler{Cache: mc, Hermes: mh}

	rr := doRequest(t, aiRouter(h), http.MethodPost, "/ai/generate",
		map[string]string{"input": "test"}, "user-7")
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when poll fails, got %d", rr.Code)
	}
}

func TestGenerateAI_SessionCacheGetFails_500(t *testing.T) {
	mc := newMockAICache()
	mc.getErr = errors.New("valkey down")
	mh := &mockHermes{runID: "r1", output: "ok"}
	h := &handler.Handler{Cache: mc, Hermes: mh}

	rr := doRequest(t, aiRouter(h), http.MethodPost, "/ai/generate",
		map[string]string{"input": "test"}, "user-8")
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when cache fails, got %d", rr.Code)
	}
}
