package handler

import (
	"context"
	"net/http"
)

// Healthz handles GET /healthz/ready
// Checks DB + Valkey connectivity. Used by K8s readiness probe and Istio sidecar.
func (h *Handler) Healthz(w http.ResponseWriter, r *http.Request) {
	ctx := context.Background()

	if err := h.DB.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "degraded",
			"db":     err.Error(),
		})
		return
	}

	if err := h.Cache.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "degraded",
			"cache":  err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
