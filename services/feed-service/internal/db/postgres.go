package db

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"feed-service/internal/model"
)

// Store is the interface for PostgreSQL read-replica operations.
// Used only for cache miss hydration and cold-start feed reconstruction.
type Store interface {
	// GetFollowerIDs returns all user IDs that follow authorID.
	// Called during fan-out on post.published events for regular authors.
	GetFollowerIDs(ctx context.Context, authorID string) ([]string, error)

	// FetchPostMeta batch-fetches post metadata for cache-miss recovery.
	FetchPostMeta(ctx context.Context, postIDs []string) ([]model.PostMeta, error)

	// ReconstructFeed rebuilds a personal feed for inactive users (cold start).
	// Returns (postID, score) pairs for the last 200 posts from followed authors.
	ReconstructFeed(ctx context.Context, userID string) ([]FeedEntry, error)

	Ping(ctx context.Context) error
}

// FeedEntry is a (postID, score) pair used during cold-start reconstruction.
type FeedEntry struct {
	PostID string
	Score  float64 // unix milliseconds (matches Valkey sorted set score)
}

// pgStore wraps pgxpool.Pool and implements Store.
type pgStore struct {
	pool *pgxpool.Pool
}

// New opens a connection pool to the PostgreSQL read replica.
func New(ctx context.Context, databaseURL string) (Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 10
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &pgStore{pool: pool}, nil
}

func (s *pgStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// ─── Follower IDs ─────────────────────────────────────────────────────────────

// GetFollowerIDs returns all follower IDs for a given author.
// Used during write fan-out for non-celebrity authors.
func (s *pgStore) GetFollowerIDs(ctx context.Context, authorID string) ([]string, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT follower_id FROM follows WHERE followee_id = $1`, authorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ─── Cache Miss Hydration ─────────────────────────────────────────────────────

// FetchPostMeta retrieves full post metadata for a batch of post IDs.
// Used as fallback when post:{pid}:meta is not in Valkey (step 6 of read path).
func (s *pgStore) FetchPostMeta(ctx context.Context, postIDs []string) ([]model.PostMeta, error) {
	if len(postIDs) == 0 {
		return nil, nil
	}

	// ANY($1) accepts a slice directly with pgx
	rows, err := s.pool.Query(ctx, `
		SELECT p.id, p.title, p.slug, COALESCE(p.excerpt, ''),
		       u.id, COALESCE(u.display_name, u.username),
		       COALESCE(array_agg(h.name) FILTER (WHERE h.name IS NOT NULL), '{}'),
		       EXTRACT(EPOCH FROM p.published_at)::bigint * 1000
		  FROM posts p
		  JOIN users u ON u.id = p.author_id
		  LEFT JOIN post_hashtags ph ON ph.post_id = p.id
		  LEFT JOIN hashtags h ON h.id = ph.hashtag_id
		 WHERE p.id = ANY($1) AND p.status = 'published'
		 GROUP BY p.id, u.id`,
		postIDs,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.PostMeta
	for rows.Next() {
		var (
			pm       model.PostMeta
			hashtags []string
		)
		if err := rows.Scan(
			&pm.PostID, &pm.Title, &pm.Slug, &pm.Excerpt,
			&pm.AuthorID, &pm.AuthorName, &hashtags, &pm.PublishedAt,
		); err != nil {
			return nil, err
		}
		pm.Hashtags = strings.Join(hashtags, ",")
		out = append(out, pm)
	}
	return out, rows.Err()
}

// ─── Cold-Start Reconstruction ────────────────────────────────────────────────

// ReconstructFeed fetches the last 200 published posts from all authors
// the user follows (limited to last 7 days). Called async when feed:{uid} is empty.
func (s *pgStore) ReconstructFeed(ctx context.Context, userID string) ([]FeedEntry, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.id,
		       EXTRACT(EPOCH FROM p.published_at)::bigint * 1000 AS score
		  FROM posts p
		 WHERE p.author_id = ANY(
		           SELECT followee_id FROM follows WHERE follower_id = $1
		       )
		   AND p.status = 'published'
		   AND p.published_at > now() - interval '7 days'
		 ORDER BY p.published_at DESC
		 LIMIT 200`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []FeedEntry
	for rows.Next() {
		var e FeedEntry
		if err := rows.Scan(&e.PostID, &e.Score); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()

}

// ErrNotFound is returned when a query matches no rows.
var ErrNotFound = errors.New("not found")
