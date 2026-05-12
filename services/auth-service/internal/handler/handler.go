package handler

import (
	"encoding/json"
	"net/http"

	"auth-service/internal/cache"
	"auth-service/internal/db"
	"auth-service/internal/token"
)

// Handler bundles all dependencies injected at startup.
// Every HTTP handler is a method on this struct so mocking is trivial in tests.
type Handler struct {
	DB    db.Store
	Cache cache.Store
	Token *token.Manager
}

// writeJSON is a helper to send a JSON response with a given status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

// writeError sends a plain-text error with the given status code.
func writeError(w http.ResponseWriter, status int, msg string) {
	http.Error(w, msg, status)
}

// decodeJSON reads the request body into v. Returns false and writes 400 on failure.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}
