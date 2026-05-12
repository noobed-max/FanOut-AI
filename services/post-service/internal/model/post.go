package model

import "time"

// Post mirrors the posts table in PostgreSQL.
// Content holds the raw Tiptap JSON document.
// ContentText is the plain-text extraction used for full-text search and CDC.
type Post struct {
	ID          string                 `json:"id"`
	AuthorID    string                 `json:"author_id"`
	Title       string                 `json:"title"`
	Slug        string                 `json:"slug"`
	Excerpt     string                 `json:"excerpt"`
	Content     map[string]interface{} `json:"content"`
	ContentText string                 `json:"content_text"`
	Status      string                 `json:"status"` // draft | published | deleted
	PublishedAt *time.Time             `json:"published_at,omitempty"`
	ViewCount   int64                  `json:"view_count"`
	Hashtags    []string               `json:"hashtags,omitempty"` // populated by join query
	CreatedAt   time.Time              `json:"created_at"`
	UpdatedAt   time.Time              `json:"updated_at"`
}
