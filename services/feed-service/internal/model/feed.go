package model

// PostMeta is the lightweight post representation stored in Valkey hashes.
// Hydrated during Pipeline 2 of the GET /feed read path.
// Stored as HSET post:{pid}:meta with string fields.
type PostMeta struct {
	PostID      string `json:"post_id"`
	Title       string `json:"title"`
	Slug        string `json:"slug"`
	Excerpt     string `json:"excerpt"`
	AuthorID    string `json:"author_id"`
	AuthorName  string `json:"author_name"`
	Hashtags    string `json:"hashtags"`     // comma-separated tag names
	PublishedAt int64  `json:"published_at"` // unix milliseconds — used as ZSET score
}

// PostEvent is the Kafka message schema emitted by post-service.
// Both post.published and feed.invalidate topics use this shape.
type PostEvent struct {
	EventType   string   `json:"event_type"` // published | edited | deleted | viewed
	PostID      string   `json:"post_id"`
	AuthorID    string   `json:"author_id"`
	Title       string   `json:"title"`
	Slug        string   `json:"slug"`
	Excerpt     string   `json:"excerpt"`
	Hashtags    []string `json:"hashtags"`
	PublishedAt *int64   `json:"published_at,omitempty"` // unix ms (may be nil for edits/deletes)
	Timestamp   int64    `json:"timestamp"`              // event creation time (unix ms)
}

// PublishedAtMs returns the publish timestamp in milliseconds.
// Falls back to Timestamp if PublishedAt is nil (edited/deleted events).
func (e *PostEvent) PublishedAtMs() int64 {
	if e.PublishedAt != nil {
		return *e.PublishedAt
	}
	return e.Timestamp
}
