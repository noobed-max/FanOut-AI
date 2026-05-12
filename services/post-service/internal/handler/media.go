package handler

import (
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const maxUploadBytes = 20 << 20 // 20 MB

// UploadMedia handles PUT /posts/{id}/media
//
// Accepts a raw binary body (image/video/pdf).
// Streams directly to Garage S3 — no temp file on disk.
//
// Key format: posts/{authorID}/{postID}/{uuid}.{ext}
// Returns: {"url": "http://10.128.0.14:3900/media-uploads/posts/..."}
func (h *Handler) UploadMedia(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	aid := authorID(r)
	if aid == "" {
		writeError(w, http.StatusBadRequest, "X-User-ID header is required")
		return
	}

	// Enforce 20MB limit before reading body
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)

	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	ext := extensionFromMime(contentType)
	key := fmt.Sprintf("posts/%s/%s/%s%s", aid, id, uuid.NewString(), ext)

	url, err := h.Media.Upload(r.Context(), key, r.Body, contentType, r.ContentLength)
	if err != nil {
		// Detect MaxBytesReader limit exceeded
		if err.Error() == "http: request body too large" {
			writeError(w, http.StatusRequestEntityTooLarge, "file too large (max 20MB)")
			return
		}
		writeError(w, http.StatusInternalServerError, "upload failed")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]string{"url": url})
}
