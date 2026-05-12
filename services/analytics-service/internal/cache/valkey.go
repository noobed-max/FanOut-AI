package cache

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	viewKeyPrefix   = "view:"   // INCR counter per post
	uniqueKeyPrefix = "unique:" // HyperLogLog per post per day
	globalFeedKey   = "feed:global"
	hllTTL          = 8 * 24 * time.Hour // keep 8 days of unique-visitor HLL
)

// Store abstracts Valkey operations for analytics counters.
type Store interface {
	// IncrViewCount increments the real-time view counter for a post.
	IncrViewCount(ctx context.Context, postID string) error
	// GetViewCount returns the live view counter (may be ahead of mat. view).
	GetViewCount(ctx context.Context, postID string) (int64, error)
	// TrackUniqueVisitor adds userID to the daily HyperLogLog for postID.
	TrackUniqueVisitor(ctx context.Context, postID, userID string) error
	// UniqueVisitorCount returns today's PFCOUNT estimate.
	UniqueVisitorCount(ctx context.Context, postID string) (int64, error)
	// IncrGlobalFeedScore increments the trending sorted set score for a post.
	IncrGlobalFeedScore(ctx context.Context, postID string) error
	Ping(ctx context.Context) error
}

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

// IncrViewCount — INCR view:{post_id} (no TTL — persistent lifetime counter)
func (s *valkeyStore) IncrViewCount(ctx context.Context, postID string) error {
	return s.rdb.Incr(ctx, viewKeyPrefix+postID).Err()
}

// GetViewCount — GET view:{post_id}
func (s *valkeyStore) GetViewCount(ctx context.Context, postID string) (int64, error) {
	n, err := s.rdb.Get(ctx, viewKeyPrefix+postID).Int64()
	if err == redis.Nil {
		return 0, nil // key doesn't exist → 0 views
	}
	return n, err
}

// TrackUniqueVisitor — PFADD unique:{post_id}:{date} {user_id}
// Sets TTL to 8 days via pipeline to avoid two round-trips.
func (s *valkeyStore) TrackUniqueVisitor(ctx context.Context, postID, userID string) error {
	key := fmt.Sprintf("%s%s:%s", uniqueKeyPrefix, postID, today())
	pipe := s.rdb.Pipeline()
	pipe.PFAdd(ctx, key, userID)
	pipe.Expire(ctx, key, hllTTL)
	_, err := pipe.Exec(ctx)
	return err
}

// UniqueVisitorCount — PFCOUNT unique:{post_id}:{today}
func (s *valkeyStore) UniqueVisitorCount(ctx context.Context, postID string) (int64, error) {
	key := fmt.Sprintf("%s%s:%s", uniqueKeyPrefix, postID, today())
	n, err := s.rdb.PFCount(ctx, key).Result()
	if err == redis.Nil {
		return 0, nil
	}
	return n, err
}

// IncrGlobalFeedScore — ZINCRBY feed:global 1 {post_id}
// Trending posts accumulate score; Feed service reads top-N.
func (s *valkeyStore) IncrGlobalFeedScore(ctx context.Context, postID string) error {
	return s.rdb.ZIncrBy(ctx, globalFeedKey, 1, postID).Err()
}

func today() string {
	return time.Now().UTC().Format("2006-01-02")
}
