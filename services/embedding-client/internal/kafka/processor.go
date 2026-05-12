package kafka

import (
	"context"
	"log"

	"embedding-client/internal/milvus"
)

// PostEvent is the schema for records on the `post.published` topic.
// Published by post-service after a post is created or edited.
type PostEvent struct {
	PostID      string  `json:"post_id"`
	AuthorID    string  `json:"author_id"`
	ContentText string  `json:"content_text"` // plain text extracted from TipTap JSON
	PublishedAt int64   `json:"published_at"` // unix ms
}

// EmbedRequest is the schema for records on the `embed.requested` topic.
// Published by search-service for on-demand embedding of query text.
type EmbedRequest struct {
	RequestID string `json:"request_id"`
	Text      string `json:"text"`
}

// publishedOps is the subset of embed.Client used by the published processor.
type publishedEmbedOps interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

// PublishedProcessor handles a single post.published event:
// embed content_text → write vector to Milvus.
type PublishedProcessor struct {
	embed  publishedEmbedOps
	milvus milvus.Writer
}

// NewPublishedProcessor creates a PublishedProcessor with injected dependencies.
func NewPublishedProcessor(e publishedEmbedOps, m milvus.Writer) *PublishedProcessor {
	return &PublishedProcessor{embed: e, milvus: m}
}

// ProcessPublished embeds the post content and upserts the vector into Milvus.
// Errors are logged at each step; the function returns the first fatal error.
func (p *PublishedProcessor) ProcessPublished(ctx context.Context, evt PostEvent) error {
	if evt.ContentText == "" {
		log.Printf("[published] skipping post %s — empty content_text", evt.PostID)
		return nil
	}

	vec, err := p.embed.Embed(ctx, evt.ContentText)
	if err != nil {
		log.Printf("[published] embed failed for post %s: %v", evt.PostID, err)
		return err
	}
	log.Printf("[published] embedded post %s (dim=%d)", evt.PostID, len(vec))

	if err := p.milvus.UpsertVector(ctx, milvus.PostVector{
		PostID:      evt.PostID,
		AuthorID:    evt.AuthorID,
		PublishedAt: evt.PublishedAt,
		Embedding:   vec,
	}); err != nil {
		log.Printf("[published] milvus upsert failed for post %s: %v", evt.PostID, err)
		return err
	}
	log.Printf("[published] ✅ post %s indexed in Milvus", evt.PostID)
	return nil
}

// requestedEmbedOps is the subset of embed.Client used by the requested processor.
type requestedEmbedOps interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

// RequestedProcessor handles a single embed.requested event:
// embed text → result cached in Valkey (by embed.Client internally).
// No Milvus write — caller reads embed:{md5(text)} from Valkey.
type RequestedProcessor struct {
	embed requestedEmbedOps
}

// NewRequestedProcessor creates a RequestedProcessor.
func NewRequestedProcessor(e requestedEmbedOps) *RequestedProcessor {
	return &RequestedProcessor{embed: e}
}

// ProcessRequested embeds the text and caches it in Valkey.
// The requestID is logged for correlation but not stored — callers read by MD5 key.
func (p *RequestedProcessor) ProcessRequested(ctx context.Context, req EmbedRequest) error {
	if req.Text == "" {
		log.Printf("[requested] empty text in request %s — skipping", req.RequestID)
		return nil
	}

	_, err := p.embed.Embed(ctx, req.Text)
	if err != nil {
		log.Printf("[requested] embed failed for request %s: %v", req.RequestID, err)
		return err
	}
	log.Printf("[requested] ✅ request %s embedded and cached", req.RequestID)
	return nil
}
