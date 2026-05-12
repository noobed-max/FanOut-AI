package fanout

import (
	"context"
	"log"
	"strings"

	"feed-service/internal/cache"
	"feed-service/internal/db"
	"feed-service/internal/model"
)

// Fanout encapsulates the celebrity vs regular-author fan-out decision logic.
// Isolated in its own package so it can be tested independently of Kafka.
type Fanout struct {
	Cache cache.Store
	DB    db.Store
}

// ProcessPublished handles a post.published Kafka event.
//
// Decision tree:
//   - Celebrity author (celeb_threshold:{aid} == "1"):
//     → write to author:{aid}:posts (pull model — readers fetch on demand)
//   - Regular author:
//     → fetch all follower IDs from PostgreSQL
//     → write to each follower's feed:{uid} (push model)
//
// In both cases: warm post:{pid}:meta in Valkey for fast hydration.
func (f *Fanout) ProcessPublished(ctx context.Context, evt model.PostEvent) error {
	score := float64(evt.PublishedAtMs())

	if f.Cache.IsCelebrity(ctx, evt.AuthorID) {
		// Celebrity path — only update author timeline
		if err := f.Cache.AddToAuthorPosts(ctx, evt.AuthorID, evt.PostID, score); err != nil {
			log.Printf("[fanout] AddToAuthorPosts(%s): %v", evt.AuthorID, err)
		}
	} else {
		// Regular author — write fan-out to every follower's feed
		followerIDs, err := f.DB.GetFollowerIDs(ctx, evt.AuthorID)
		if err != nil {
			log.Printf("[fanout] GetFollowerIDs(%s): %v", evt.AuthorID, err)
			// Non-fatal — continue to warm post meta
		}
		for _, uid := range followerIDs {
			if err := f.Cache.AddToFeed(ctx, uid, evt.PostID, score); err != nil {
				log.Printf("[fanout] AddToFeed(%s, %s): %v", uid, evt.PostID, err)
			}
		}
	}

	// Always warm post metadata regardless of celebrity status
	return f.Cache.SetPostMeta(ctx, toPostMeta(evt))
}

// ProcessInvalidate handles a feed.invalidate Kafka event.
// Updates the celebrity's author timeline and warms post metadata.
func (f *Fanout) ProcessInvalidate(ctx context.Context, evt model.PostEvent) error {
	score := float64(evt.PublishedAtMs())

	if err := f.Cache.AddToAuthorPosts(ctx, evt.AuthorID, evt.PostID, score); err != nil {
		log.Printf("[fanout] ProcessInvalidate AddToAuthorPosts(%s): %v", evt.AuthorID, err)
	}

	return f.Cache.SetPostMeta(ctx, toPostMeta(evt))
}

// toPostMeta converts a PostEvent into a PostMeta for Valkey caching.
func toPostMeta(evt model.PostEvent) model.PostMeta {
	return model.PostMeta{
		PostID:      evt.PostID,
		AuthorID:    evt.AuthorID,
		Title:       evt.Title,
		Slug:        evt.Slug,
		Excerpt:     evt.Excerpt,
		Hashtags:    strings.Join(evt.Hashtags, ","),
		PublishedAt: evt.PublishedAtMs(),
	}
}
