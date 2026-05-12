package cache

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"feed-service/internal/model"
)

const (
	feedTTL    = 7 * 24 * time.Hour // personal feed key expiry (refreshed on read+write)
	postMetaTTL = 24 * time.Hour    // post:{pid}:meta hash expiry
	feedCap    = 800                 // max entries in any personal feed sorted set
)

// Store is the interface for all Valkey operations.
// Keeping it interface-driven allows in-memory mocks in tests.
type Store interface {
	// Personal feed — ZSET feed:{uid}, score = publishedAt ms
	GetPersonalFeed(ctx context.Context, userID string, cursorTS int64, limit int) ([]string, error)
	AddToFeed(ctx context.Context, userID, postID string, score float64) error

	// Celebrity pull — SMEMBERS user:{uid}:celeb_follows
	GetCelebFollows(ctx context.Context, userID string) ([]string, error)
	// Celebrity timeline — ZSET author:{aid}:posts
	GetAuthorPosts(ctx context.Context, authorID string, cursorTS int64, limit int) ([]string, error)
	AddToAuthorPosts(ctx context.Context, authorID, postID string, score float64) error

	// Global trending — ZSET feed:global
	GetGlobalFeed(ctx context.Context, cursorTS int64, limit int) ([]string, error)

	// Post metadata hydration — HASH post:{pid}:meta
	HydratePosts(ctx context.Context, ids []string) ([]model.PostMeta, []string) // (found, misses)
	SetPostMeta(ctx context.Context, meta model.PostMeta) error

	// Celebrity flag — STRING celeb_threshold:{aid}
	IsCelebrity(ctx context.Context, authorID string) bool

	Ping(ctx context.Context) error
}

// valkeyStore wraps a go-redis client.
type valkeyStore struct {
	rdb *redis.Client
}

// New creates a Valkey-backed Store.
func New(addr, password string) Store {
	rdb := redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
		PoolSize:     20,
		MinIdleConns: 5,
	})
	return &valkeyStore{rdb: rdb}
}

func (s *valkeyStore) Ping(ctx context.Context) error {
	return s.rdb.Ping(ctx).Err()
}

// ─── Personal Feed ────────────────────────────────────────────────────────────

// GetPersonalFeed returns up to `limit` post IDs from feed:{uid} sorted set,
// with score < cursorTS (for cursor-based pagination). Refreshes the TTL.
func (s *valkeyStore) GetPersonalFeed(ctx context.Context, userID string, cursorTS int64, limit int) ([]string, error) {
	key := fmt.Sprintf("feed:%s", userID)
	pipe := s.rdb.Pipeline()

	zCmd := pipe.ZRevRangeByScore(ctx, key, &redis.ZRangeBy{
		Max:    strconv.FormatInt(cursorTS, 10),
		Min:    "-inf",
		Offset: 0,
		Count:  int64(limit),
	})
	pipe.Expire(ctx, key, feedTTL) // refresh TTL on every read

	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	return zCmd.Result()
}

// AddToFeed adds postID to feed:{uid} with the given score and trims to feedCap.
func (s *valkeyStore) AddToFeed(ctx context.Context, userID, postID string, score float64) error {
	key := fmt.Sprintf("feed:%s", userID)
	pipe := s.rdb.Pipeline()
	pipe.ZAdd(ctx, key, redis.Z{Score: score, Member: postID})
	pipe.ZRemRangeByRank(ctx, key, 0, -feedCap-1) // trim oldest beyond cap
	pipe.Expire(ctx, key, feedTTL)
	_, err := pipe.Exec(ctx)
	return err
}

// ─── Celebrity Pull ───────────────────────────────────────────────────────────

// GetCelebFollows returns the set of celebrity author IDs this user follows.
func (s *valkeyStore) GetCelebFollows(ctx context.Context, userID string) ([]string, error) {
	return s.rdb.SMembers(ctx, fmt.Sprintf("user:%s:celeb_follows", userID)).Result()
}

// GetAuthorPosts returns recent post IDs from author:{aid}:posts.
func (s *valkeyStore) GetAuthorPosts(ctx context.Context, authorID string, cursorTS int64, limit int) ([]string, error) {
	return s.rdb.ZRevRangeByScore(ctx, fmt.Sprintf("author:%s:posts", authorID), &redis.ZRangeBy{
		Max:   strconv.FormatInt(cursorTS, 10),
		Min:   "-inf",
		Count: int64(limit),
	}).Result()
}

// AddToAuthorPosts adds a post to author:{aid}:posts sorted set.
func (s *valkeyStore) AddToAuthorPosts(ctx context.Context, authorID, postID string, score float64) error {
	return s.rdb.ZAdd(ctx, fmt.Sprintf("author:%s:posts", authorID),
		redis.Z{Score: score, Member: postID},
	).Err()
}

// ─── Global Feed ──────────────────────────────────────────────────────────────

// GetGlobalFeed returns trending post IDs from feed:global.
func (s *valkeyStore) GetGlobalFeed(ctx context.Context, cursorTS int64, limit int) ([]string, error) {
	return s.rdb.ZRevRangeByScore(ctx, "feed:global", &redis.ZRangeBy{
		Max:   strconv.FormatInt(cursorTS, 10),
		Min:   "-inf",
		Count: int64(limit),
	}).Result()
}

// ─── Post Metadata Hydration ──────────────────────────────────────────────────

// HydratePosts batch-fetches post metadata using a single pipeline round-trip.
// Returns (found posts, IDs that were cache misses).
func (s *valkeyStore) HydratePosts(ctx context.Context, ids []string) ([]model.PostMeta, []string) {
	if len(ids) == 0 {
		return nil, nil
	}
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.MapStringStringCmd, len(ids))
	for i, id := range ids {
		cmds[i] = pipe.HGetAll(ctx, fmt.Sprintf("post:%s:meta", id))
	}
	pipe.Exec(ctx) //nolint:errcheck

	var found []model.PostMeta
	var misses []string
	for i, cmd := range cmds {
		m, err := cmd.Result()
		if err != nil || len(m) == 0 {
			misses = append(misses, ids[i])
			continue
		}
		ts, _ := strconv.ParseInt(m["published_at"], 10, 64)
		found = append(found, model.PostMeta{
			PostID:      ids[i],
			Title:       m["title"],
			Slug:        m["slug"],
			Excerpt:     m["excerpt"],
			AuthorID:    m["author_id"],
			AuthorName:  m["author_name"],
			Hashtags:    m["hashtags"],
			PublishedAt: ts,
		})
	}
	return found, misses
}

// SetPostMeta writes post metadata to Valkey hash post:{pid}:meta with 24h TTL.
func (s *valkeyStore) SetPostMeta(ctx context.Context, meta model.PostMeta) error {
	key := fmt.Sprintf("post:%s:meta", meta.PostID)
	pipe := s.rdb.Pipeline()
	pipe.HSet(ctx, key,
		"title", meta.Title,
		"slug", meta.Slug,
		"excerpt", meta.Excerpt,
		"author_id", meta.AuthorID,
		"author_name", meta.AuthorName,
		"hashtags", meta.Hashtags,
		"published_at", strconv.FormatInt(meta.PublishedAt, 10),
	)
	pipe.Expire(ctx, key, postMetaTTL)
	_, err := pipe.Exec(ctx)
	return err
}

// ─── Celebrity Flag ───────────────────────────────────────────────────────────

// IsCelebrity checks celeb_threshold:{aid} in Valkey.
// Returns true if the key exists and equals "1".
// Key is set by an external cron job every 15 minutes.
func (s *valkeyStore) IsCelebrity(ctx context.Context, authorID string) bool {
	val, err := s.rdb.Get(ctx, fmt.Sprintf("celeb_threshold:%s", authorID)).Result()
	return err == nil && val == "1"
}
