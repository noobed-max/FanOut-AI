package handler

import (
	"encoding/json"
	"net/http"

	"analytics-service/internal/cache"
	"analytics-service/internal/db"
)

// Handler bundles dependencies for all analytics HTTP handlers.
type Handler struct {
	DB    db.Store
	Cache cache.Store
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}
