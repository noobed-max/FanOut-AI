package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"post-service/internal/db"
	"post-service/internal/kafka"
)

// DeletePost handles DELETE /posts/{id}
//
// Soft delete: sets status='deleted' and deleted_at=now() in DB.
// The row is not physically removed — Debezium CDC will propagate the change.
//
// Ownership: author_id check is embedded in the WHERE clause.
// Returns 404 if the post does not exist or belongs to another author.
func (h *Handler) DeletePost(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	aid := authorID(r)
	if aid == "" {
		writeError(w, http.StatusBadRequest, "X-User-ID header is required")
		return
	}

	if err := h.DB.SoftDeletePost(r.Context(), id, aid); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "post not found or you do not own it")
			return
		}
		writeError(w, http.StatusInternalServerError, "delete failed")
		return
	}

	_ = h.Kafka.Publish(r.Context(), "post.deleted", kafka.PostEvent{
		EventType: "deleted",
		PostID:    id,
		AuthorID:  aid,
		Timestamp: time.Now().UTC(),
	})

	w.WriteHeader(http.StatusNoContent)
}
