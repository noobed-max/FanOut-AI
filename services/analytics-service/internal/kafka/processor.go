package kafka

import (
	"context"
	"log"
)

// viewedCacheOps is the subset of cache.Store used by the viewed processor.
type viewedCacheOps interface {
	IncrViewCount(ctx context.Context, postID string) error
	TrackUniqueVisitor(ctx context.Context, postID, userID string) error
	IncrGlobalFeedScore(ctx context.Context, postID string) error
}

// viewedDBOps is the subset of db.Store used by the viewed processor.
type viewedDBOps interface {
	IncrPostViewCount(ctx context.Context, postID string) error
}

// ViewedProcessor handles the business logic for a single post.viewed event.
// Decoupled from Kafka infrastructure — testable via direct calls.
type ViewedProcessor struct {
	cache viewedCacheOps
	db    viewedDBOps
}

// NewViewedProcessor creates a ViewedProcessor with injected dependencies.
func NewViewedProcessor(c viewedCacheOps, d viewedDBOps) *ViewedProcessor {
	return &ViewedProcessor{cache: c, db: d}
}

// ProcessViewed applies all four side effects for a view event:
//  1. INCR view:{post_id}
//  2. PFADD unique:{post_id}:{day} {user_id}
//  3. ZINCRBY feed:global
//  4. UPDATE posts.view_count + 1
func (p *ViewedProcessor) ProcessViewed(ctx context.Context, evt ViewedEvent) error {
	if err := p.cache.IncrViewCount(ctx, evt.PostID); err != nil {
		log.Printf("IncrViewCount %s: %v", evt.PostID, err)
	}
	if err := p.cache.TrackUniqueVisitor(ctx, evt.PostID, evt.UserID); err != nil {
		log.Printf("TrackUniqueVisitor %s: %v", evt.PostID, err)
	}
	if err := p.cache.IncrGlobalFeedScore(ctx, evt.PostID); err != nil {
		log.Printf("IncrGlobalFeedScore %s: %v", evt.PostID, err)
	}
	if err := p.db.IncrPostViewCount(ctx, evt.PostID); err != nil {
		log.Printf("IncrPostViewCount %s: %v", evt.PostID, err)
	}
	return nil
}

// publishedDBOps is the subset of db.Store used by the published processor.
type publishedDBOps interface {
	IncrHashtagCounts(ctx context.Context, names []string) error
}

// PublishedProcessor handles the business logic for a single post.published event.
type PublishedProcessor struct {
	db publishedDBOps
}

// NewPublishedProcessor creates a PublishedProcessor with injected DB.
func NewPublishedProcessor(d publishedDBOps) *PublishedProcessor {
	return &PublishedProcessor{db: d}
}

// ProcessPublished increments hashtag post_count for each hashtag in the event.
// No-op if Hashtags is empty.
func (p *PublishedProcessor) ProcessPublished(ctx context.Context, evt PublishedEvent) error {
	if len(evt.Hashtags) == 0 {
		return nil
	}
	return p.db.IncrHashtagCounts(ctx, evt.Hashtags)
}
