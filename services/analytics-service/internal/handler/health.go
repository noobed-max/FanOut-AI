package handler

import (
	"context"
	"net/http"
)

// Healthz handles GET /healthz/ready and GET /healthz/live.
// Checks both Valkey and PostgreSQL connectivity.
func (h *Handler) Healthz(w http.ResponseWriter, r *http.Request) {
	ctx := context.Background()

	dbErr := h.DB.Ping(ctx)
	cacheErr := h.Cache.Ping(ctx)

	if dbErr != nil || cacheErr != nil {
		resp := map[string]string{"status": "degraded"}
		if dbErr != nil {
			resp["db"] = dbErr.Error()
		}
		if cacheErr != nil {
			resp["cache"] = cacheErr.Error()
		}
		writeJSON(w, http.StatusServiceUnavailable, resp)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
