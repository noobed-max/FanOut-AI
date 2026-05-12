package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"post-service/internal/db"
	"post-service/internal/kafka"
)

// GetPost handles GET /posts/{slug}
//
// Flow:
//  1. Look up post by slug (deleted posts return 404)
//  2. Attach hashtags from post_hashtags join
//  3. Emit post.viewed event to Kafka (analytics counter)
//  4. Return post JSON
func (h *Handler) GetPost(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")

	post, err := h.DB.GetPostBySlug(r.Context(), slug)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "post not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	tags, _ := h.DB.GetHashtagsByPostID(r.Context(), post.ID)
	post.Hashtags = tags

	// Emit view event for analytics — fire-and-forget via goroutine so
	// Kafka latency never blocks the HTTP response.
	go func() {
		_ = h.Kafka.Publish(r.Context(), "post.viewed", kafka.PostEvent{
			EventType: "viewed",
			PostID:    post.ID,
			AuthorID:  post.AuthorID,
			Slug:      post.Slug,
			Timestamp: time.Now().UTC(),
		})
	}()

	writeJSON(w, http.StatusOK, post)
}
