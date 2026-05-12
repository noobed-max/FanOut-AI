package handler

import (
	"context"
	"net/http"
)

// Healthz handles GET /healthz/ready and GET /healthz/live.
// Probes both Milvus and OpenSearch. Returns 503 with error details if either is down.
func (h *Handler) Healthz(w http.ResponseWriter, r *http.Request) {
	ctx := context.Background()

	milvusErr := h.Milvus.Ping(ctx)
	osErr := h.OpenSearch.Ping(ctx)

	if milvusErr != nil || osErr != nil {
		resp := map[string]string{"status": "degraded"}
		if milvusErr != nil {
			resp["milvus"] = milvusErr.Error()
		}
		if osErr != nil {
			resp["opensearch"] = osErr.Error()
		}
		writeJSON(w, http.StatusServiceUnavailable, resp)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
