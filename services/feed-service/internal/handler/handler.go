package handler

import (
	"encoding/json"
	"net/http"

	"feed-service/internal/cache"
	"feed-service/internal/db"
)

// Handler bundles all injected dependencies for the feed HTTP handlers.
type Handler struct {
	Cache cache.Store
	DB    db.Store
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

func writeError(w http.ResponseWriter, status int, msg string) {
	http.Error(w, msg, status)
}
