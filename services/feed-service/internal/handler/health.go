package handler

import (
	"context"
	"net/http"
)

// Healthz handles GET /healthz/ready and GET /healthz/live.
// Checks both Valkey and PostgreSQL read-replica connectivity.
// Returns 503 with details if either dependency is unavailable.
func (h *Handler) Healthz(w http.ResponseWriter, r *http.Request) {
	ctx := context.Background()

	cacheErr := h.Cache.Ping(ctx)
	dbErr := h.DB.Ping(ctx)

	if cacheErr != nil || dbErr != nil {
		resp := map[string]string{"status": "degraded"}
		if cacheErr != nil {
			resp["cache"] = cacheErr.Error()
		}
		if dbErr != nil {
			resp["db"] = dbErr.Error()
		}
		writeJSON(w, http.StatusServiceUnavailable, resp)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
