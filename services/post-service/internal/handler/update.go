package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"post-service/internal/db"
	"post-service/internal/kafka"
)

type updateReq struct {
	Title    *string                `json:"title"`
	Excerpt  *string                `json:"excerpt"`
	Content  map[string]interface{} `json:"content"`
	Hashtags []string               `json:"hashtags"`
	Publish  *bool                  `json:"publish"`
}

// UpdatePost handles PATCH /posts/{id}
//
// Ownership: author_id check is embedded in the UPDATE WHERE clause.
// Partial update: only non-nil pointer fields are written to the DB.
//
// Flow:
//  1. Read post ID from URL + X-User-ID from header
//  2. Decode PATCH body (all fields optional)
//  3. Build dynamic UPDATE SET clause
//  4. Upsert new hashtags if provided
//  5. Emit post.edited event
//  6. If celebrity: emit feed.invalidate
func (h *Handler) UpdatePost(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	aid := authorID(r)
	if aid == "" {
		writeError(w, http.StatusBadRequest, "X-User-ID header is required")
		return
	}

	var req updateReq
	if !decodeJSON(w, r, &req) {
		return
	}

	params := db.UpdatePostParams{
		Title:   req.Title,
		Excerpt: req.Excerpt,
		Content: req.Content,
	}

	// If content changed, re-extract plain text for FTS
	if req.Content != nil {
		ct := extractText(req.Content)
		params.ContentText = &ct
	}

	// Handle publish toggle
	if req.Publish != nil && *req.Publish {
		published := "published"
		now := time.Now().UTC()
		params.Status = &published
		params.PublishedAt = &now
	}

	post, err := h.DB.UpdatePost(r.Context(), id, aid, params)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "post not found or you do not own it")
			return
		}
		writeError(w, http.StatusInternalServerError, "update failed")
		return
	}

	if len(req.Hashtags) > 0 {
		_ = h.DB.UpsertHashtags(r.Context(), id, req.Hashtags)
		post.Hashtags = req.Hashtags
	} else {
		tags, _ := h.DB.GetHashtagsByPostID(r.Context(), id)
		post.Hashtags = tags
	}

	evt := kafka.PostEvent{
		EventType: "edited",
		PostID:    id,
		AuthorID:  aid,
		Slug:      post.Slug,
		Title:     post.Title,
		Hashtags:  post.Hashtags,
		Timestamp: time.Now().UTC(),
	}
	_ = h.Kafka.Publish(r.Context(), "post.edited", evt)

	if celeb, _ := h.DB.IsAuthorCelebrity(r.Context(), aid); celeb {
		_ = h.Kafka.Publish(r.Context(), "feed.invalidate", evt)
	}

	writeJSON(w, http.StatusOK, post)
}
