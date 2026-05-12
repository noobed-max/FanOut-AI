package handler

import (
	"encoding/json"
	"net/http"

	"post-service/internal/cache"
	"post-service/internal/db"
	"post-service/internal/hermes"
	"post-service/internal/kafka"
	"post-service/internal/s3"
)

// Handler bundles all injected dependencies.
// Every HTTP handler is a method on this struct — clean for testing.
type Handler struct {
	DB     db.Store
	Kafka  kafka.Producer
	Media  s3.MediaStore
	Bucket string // e.g. "media-uploads"
	Cache  cache.Store    // AI session + system prompt store
	Hermes hermes.Client  // Hermes agent REST client
}

// writeJSON writes a JSON-encoded response with Content-Type and status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

// writeError sends a plain-text error body and status code.
func writeError(w http.ResponseWriter, status int, msg string) {
	http.Error(w, msg, status)
}

// decodeJSON decodes r.Body into v. Returns false and writes 400 on failure.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

// authorID extracts X-User-ID injected by Kong after JWT verification.
// Returns "" if missing — handlers must reject this as 400.
func authorID(r *http.Request) string {
	return r.Header.Get("X-User-ID")
}
