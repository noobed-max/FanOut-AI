package handler

import (
	"encoding/json"
	"net/http"

	"search-service/internal/embed"
	"search-service/internal/milvus"
	"search-service/internal/opensearch"
)

// Handler bundles all injected dependencies for search HTTP handlers.
type Handler struct {
	Embed      embed.Client
	Milvus     milvus.Client
	OpenSearch opensearch.Client
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}
