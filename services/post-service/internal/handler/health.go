package handler

import (
	"context"
	"net/http"
)

// Healthz handles GET /healthz/ready and GET /healthz/live
// Checks DB connectivity. Used by K8s readiness probe.
func (h *Handler) Healthz(w http.ResponseWriter, r *http.Request) {
	ctx := context.Background()

	if err := h.DB.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "degraded",
			"db":     err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
