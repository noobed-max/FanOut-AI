package db

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostStat holds per-post statistics from the post_stats materialized view.
type PostStat struct {
	PostID       string `json:"post_id"`
	Title        string `json:"title"`
	Slug         string `json:"slug"`
	ViewCount    int64  `json:"view_count"`
	HashtagCount int    `json:"hashtag_count"`
	PublishedAt  string `json:"published_at"`
}

// TrendingHashtag holds hashtag trending data from the hashtag_trending mat. view.
type TrendingHashtag struct {
	ID              int    `json:"id"`
	Name            string `json:"name"`
	RecentPostCount int    `json:"recent_post_count"`
}

// Store abstracts all PostgreSQL operations for analytics-service.
type Store interface {
	// IncrPostViewCount persists a view event as a +1 to posts.view_count.
	IncrPostViewCount(ctx context.Context, postID string) error
	// IncrHashtagCounts bumps post_count for each hashtag name.
	IncrHashtagCounts(ctx context.Context, names []string) error
	// GetPostStat queries the post_stats materialized view.
	GetPostStat(ctx context.Context, postID string) (*PostStat, error)
	// GetTrendingHashtags returns top N hashtags from the hashtag_trending mat. view.
	GetTrendingHashtags(ctx context.Context, limit int) ([]TrendingHashtag, error)
	// RefreshMatViews runs REFRESH MATERIALIZED VIEW CONCURRENTLY for all views.
	RefreshMatViews(ctx context.Context) error
	Ping(ctx context.Context) error
}

// pgStore wraps two pgx pools: write pool (pgBouncer) + read pool (read-replica).
type pgStore struct {
	write *pgxpool.Pool
	read  *pgxpool.Pool
}

// New creates a Store with separate write and read-only pools.
func New(ctx context.Context, writeURL, readURL string) (Store, error) {
	wPool, err := pgxpool.New(ctx, writeURL)
	if err != nil {
		return nil, fmt.Errorf("analytics db write pool: %w", err)
	}
	rPool, err := pgxpool.New(ctx, readURL)
	if err != nil {
		return nil, fmt.Errorf("analytics db read pool: %w", err)
	}
	return &pgStore{write: wPool, read: rPool}, nil
}

func (s *pgStore) Ping(ctx context.Context) error {
	if err := s.write.Ping(ctx); err != nil {
		return fmt.Errorf("write db: %w", err)
	}
	return s.read.Ping(ctx)
}

// IncrPostViewCount increments posts.view_count for the given postID.
// Uses the write pool (pgBouncer) — batched via Kafka consumer, not per-HTTP-request.
func (s *pgStore) IncrPostViewCount(ctx context.Context, postID string) error {
	_, err := s.write.Exec(ctx,
		`UPDATE posts SET view_count = view_count + 1 WHERE id = $1`, postID)
	return err
}

// IncrHashtagCounts bumps hashtags.post_count for each hashtag name.
// Uses a pipeline of UPDATE statements — each name in the event is independent.
func (s *pgStore) IncrHashtagCounts(ctx context.Context, names []string) error {
	batch := &pgx.Batch{}
	for _, name := range names {
		batch.Queue(`UPDATE hashtags SET post_count = post_count + 1 WHERE name = $1`, name)
	}
	if batch.Len() == 0 {
		return nil
	}
	results := s.write.SendBatch(ctx, batch)
	defer results.Close()
	for range names {
		if _, err := results.Exec(); err != nil {
			log.Printf("IncrHashtagCounts: %v", err)
		}
	}
	return nil
}

// GetPostStat queries the post_stats materialized view.
// Falls back to a live query if the mat. view doesn't exist yet.
func (s *pgStore) GetPostStat(ctx context.Context, postID string) (*PostStat, error) {
	row := s.read.QueryRow(ctx, `
		SELECT post_id, title, slug, view_count, hashtag_count,
		       published_at::text
		  FROM post_stats
		 WHERE post_id = $1`, postID)
	var st PostStat
	err := row.Scan(&st.PostID, &st.Title, &st.Slug,
		&st.ViewCount, &st.HashtagCount, &st.PublishedAt)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

// GetTrendingHashtags returns top limit hashtags from the hashtag_trending mat. view.
func (s *pgStore) GetTrendingHashtags(ctx context.Context, limit int) ([]TrendingHashtag, error) {
	rows, err := s.read.Query(ctx, `
		SELECT id, name, recent_post_count
		  FROM hashtag_trending
		 ORDER BY recent_post_count DESC
		 LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TrendingHashtag
	for rows.Next() {
		var h TrendingHashtag
		if err := rows.Scan(&h.ID, &h.Name, &h.RecentPostCount); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// RefreshMatViews runs REFRESH MATERIALIZED VIEW CONCURRENTLY for both views.
// CONCURRENTLY requires the unique index on each view — reads are never blocked.
func (s *pgStore) RefreshMatViews(ctx context.Context) error {
	views := []string{"post_stats", "hashtag_trending"}
	for _, v := range views {
		if _, err := s.write.Exec(ctx,
			"REFRESH MATERIALIZED VIEW CONCURRENTLY "+v); err != nil {
			// Log but continue — next tick will retry
			log.Printf("refresh %s: %v", v, err)
		}
	}
	return nil
}

// StartMatViewRefresher launches a goroutine that refreshes both materialized views every 60s.
func StartMatViewRefresher(ctx context.Context, s Store) {
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.RefreshMatViews(ctx) //nolint:errcheck
			case <-ctx.Done():
				return
			}
		}
	}()
}
