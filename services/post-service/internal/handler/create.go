package handler

import (
	"net/http"
	"strings"
	"time"

	"post-service/internal/db"
	"post-service/internal/kafka"
)

type createReq struct {
	Title    string                 `json:"title"`
	Excerpt  string                 `json:"excerpt"`
	Content  map[string]interface{} `json:"content"`  // Tiptap JSON document
	Hashtags []string               `json:"hashtags"` // e.g. ["go","platform"]
	Publish  bool                   `json:"publish"`  // true = status=published
}

// CreatePost handles POST /posts
//
// Flow:
//  1. Read X-User-ID from header (set by Kong after JWT verification)
//  2. Validate required fields
//  3. Generate unique slug from title + UUID suffix
//  4. Extract plain text from Tiptap JSON for full-text search
//  5. INSERT into posts table
//  6. Upsert hashtags + link to post via post_hashtags
//  7. If publish=true: emit post.published Kafka event
//  8. If author has >10k followers: also emit feed.invalidate
func (h *Handler) CreatePost(w http.ResponseWriter, r *http.Request) {
	aid := authorID(r)
	if aid == "" {
		writeError(w, http.StatusBadRequest, "X-User-ID header is required")
		return
	}

	var req createReq
	if !decodeJSON(w, r, &req) {
		return
	}

	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	if req.Content == nil {
		writeError(w, http.StatusBadRequest, "content (Tiptap JSON) is required")
		return
	}

	slug := uniqueSlug(req.Title)
	contentText := extractText(req.Content)

	status := "draft"
	var publishedAt *time.Time
	if req.Publish {
		status = "published"
		now := time.Now().UTC()
		publishedAt = &now
	}

	post, err := h.DB.CreatePost(r.Context(), db.CreatePostParams{
		AuthorID:    aid,
		Title:       req.Title,
		Slug:        slug,
		Excerpt:     req.Excerpt,
		Content:     req.Content,
		ContentText: contentText,
		Status:      status,
		PublishedAt: publishedAt,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create post")
		return
	}

	if len(req.Hashtags) > 0 {
		// Non-fatal — post is already created; hashtag failure shouldn't block response
		_ = h.DB.UpsertHashtags(r.Context(), post.ID, req.Hashtags)
		post.Hashtags = req.Hashtags
	}

	if req.Publish {
		evt := kafka.PostEvent{
			EventType:   "published",
			PostID:      post.ID,
			AuthorID:    aid,
			Slug:        slug,
			Title:       req.Title,
			Excerpt:     req.Excerpt,
			Hashtags:    req.Hashtags,
			PublishedAt: publishedAt,
			Timestamp:   time.Now().UTC(),
		}
		// Kafka failures are non-fatal at the HTTP layer — events will be replayed
		// by the Debezium CDC connector which tails the posts table WAL.
		_ = h.Kafka.Publish(r.Context(), "post.published", evt)

		if celeb, _ := h.DB.IsAuthorCelebrity(r.Context(), aid); celeb {
			_ = h.Kafka.Publish(r.Context(), "feed.invalidate", evt)
		}
	}

	writeJSON(w, http.StatusCreated, post)
}
