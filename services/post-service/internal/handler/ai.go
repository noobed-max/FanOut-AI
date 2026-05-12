package handler

import (
	"encoding/json"
	"log"
	"net/http"

	"post-service/internal/hermes"
)

// ─── POST /ai/session/start ──────────────────────────────────────────────────

// StartAISession creates an ephemeral AI session for the authenticated user.
// Sets ai_session:{user_id} = "[]" with 30-minute sliding TTL.
func (h *Handler) StartAISession(w http.ResponseWriter, r *http.Request) {
	userID := authorID(r)
	if userID == "" {
		log.Println("[ai] StartAISession: missing X-User-ID header")
		writeError(w, http.StatusUnauthorized, "X-User-ID header required")
		return
	}

	if err := h.Cache.SetSession(r.Context(), userID, "[]"); err != nil {
		log.Printf("[ai] StartAISession: failed to create session for %s: %v", userID, err)
		writeError(w, http.StatusInternalServerError, "session store error")
		return
	}

	log.Printf("[ai] session started for user %s", userID)
	writeJSON(w, http.StatusCreated, map[string]bool{"session_active": true})
}

// ─── DELETE /ai/session ───────────────────────────────────────────────────────

// EndAISession deletes the user's AI session from Valkey immediately.
// Called when the user closes the AI panel or logs out.
func (h *Handler) EndAISession(w http.ResponseWriter, r *http.Request) {
	userID := authorID(r)
	if userID == "" {
		writeError(w, http.StatusUnauthorized, "X-User-ID header required")
		return
	}

	if err := h.Cache.DelSession(r.Context(), userID); err != nil {
		log.Printf("[ai] EndAISession: failed to delete session for %s: %v", userID, err)
		// Non-fatal — session will expire via TTL anyway
	}

	log.Printf("[ai] session ended for user %s", userID)
	w.WriteHeader(http.StatusNoContent)
}

// ─── POST /ai/generate ────────────────────────────────────────────────────────

type generateRequest struct {
	Input string `json:"input"`
}

type generateResponse struct {
	Output string `json:"output"`
}

// GenerateAI is the main AI chat endpoint.
//
// Flow:
//  1. Load conversation history from Valkey
//  2. If turn=0 (empty history): prepend system_prompt to input
//  3. POST /v1/runs to Hermes (async run start)
//  4. Poll GET /v1/runs/{run_id} until completed (max 60s)
//  5. Append user+assistant turns to history
//  6. SET ai_session:{user_id} with refreshed 30m TTL
//  7. Return { output: "..." }
func (h *Handler) GenerateAI(w http.ResponseWriter, r *http.Request) {
	userID := authorID(r)
	if userID == "" {
		writeError(w, http.StatusUnauthorized, "X-User-ID header required")
		return
	}

	var req generateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Input == "" {
		writeError(w, http.StatusBadRequest, "input is required")
		return
	}

	ctx := r.Context()

	// ── Step 1: Load session history ─────────────────────────────────────────
	rawHistory, err := h.Cache.GetSession(ctx, userID)
	if err != nil {
		log.Printf("[ai] GenerateAI: GetSession failed for %s: %v", userID, err)
		writeError(w, http.StatusInternalServerError, "session read error")
		return
	}

	var history []hermes.ConversationTurn
	if err := json.Unmarshal([]byte(rawHistory), &history); err != nil {
		log.Printf("[ai] GenerateAI: corrupt history for %s (resetting): %v", userID, err)
		history = nil // reset corrupt session — treat as new
	}
	log.Printf("[ai] GenerateAI: user=%s history_turns=%d", userID, len(history))

	// ── Step 2: Prepend system prompt on first message ────────────────────────
	input := req.Input
	if len(history) == 0 {
		prompt, err := h.Cache.GetSystemPrompt(ctx)
		if err != nil {
			log.Printf("[ai] GenerateAI: could not load system prompt: %v (proceeding without)", err)
		}
		if prompt != "" {
			input = prompt + "\n\n" + input
			log.Printf("[ai] GenerateAI: system prompt prepended (len=%d)", len(prompt))
		}
	}

	// ── Step 3: Start Hermes run ──────────────────────────────────────────────
	runID, err := h.Hermes.StartRun(ctx, input, history)
	if err != nil {
		log.Printf("[ai] GenerateAI: Hermes StartRun failed for user %s: %v", userID, err)
		writeError(w, http.StatusServiceUnavailable, "AI service unavailable")
		return
	}

	// ── Step 4: Poll until completed ─────────────────────────────────────────
	output, err := h.Hermes.PollRun(ctx, runID)
	if err != nil {
		log.Printf("[ai] GenerateAI: Hermes PollRun failed run=%s user=%s: %v", runID, userID, err)
		writeError(w, http.StatusServiceUnavailable, "AI run failed or timed out")
		return
	}
	log.Printf("[ai] GenerateAI: run=%s completed output_len=%d", runID, len(output))

	// ── Step 5+6: Update history and refresh TTL ──────────────────────────────
	history = append(history,
		hermes.ConversationTurn{Role: "user", Content: req.Input},        // original input, not prefixed
		hermes.ConversationTurn{Role: "assistant", Content: output},
	)
	updatedHistory, err := json.Marshal(history)
	if err != nil {
		log.Printf("[ai] GenerateAI: failed to marshal history for %s: %v", userID, err)
	} else {
		if err := h.Cache.SetSession(ctx, userID, string(updatedHistory)); err != nil {
			log.Printf("[ai] GenerateAI: SetSession failed for %s: %v (session TTL not refreshed)", userID, err)
		}
	}

	// ── Step 7: Return output ─────────────────────────────────────────────────
	writeJSON(w, http.StatusOK, generateResponse{Output: output})
}
