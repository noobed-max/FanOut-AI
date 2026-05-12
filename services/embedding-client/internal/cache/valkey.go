package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	embedEndpointKey = "embed:endpoint:current"
	vectorCacheTTL   = time.Hour
)

// Store abstracts Valkey operations needed by the embedding client.
type Store interface {
	// GetEndpoint returns the current Colab ngrok URL from Valkey.
	GetEndpoint(ctx context.Context) (string, error)
	// GetCachedVector retrieves a JSON-encoded float32 vector by cache key.
	GetCachedVector(ctx context.Context, key string) ([]float32, error)
	// SetCachedVector stores an embedding vector with a 1h TTL.
	SetCachedVector(ctx context.Context, key string, vec []float32) error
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
		PoolSize:     10,
		MinIdleConns: 3,
	})
	return &valkeyStore{rdb: rdb}
}

func (s *valkeyStore) Ping(ctx context.Context) error {
	return s.rdb.Ping(ctx).Err()
}

// GetEndpoint reads embed:endpoint:current — the Colab Flask server ngrok URL.
func (s *valkeyStore) GetEndpoint(ctx context.Context) (string, error) {
	url, err := s.rdb.Get(ctx, embedEndpointKey).Result()
	if err != nil {
		return "", fmt.Errorf("embed endpoint not in Valkey (%s): %w", embedEndpointKey, err)
	}
	return url, nil
}

// GetCachedVector retrieves a JSON-encoded float32 slice by key.
// Returns redis.Nil on cache miss — caller should treat as non-error.
func (s *valkeyStore) GetCachedVector(ctx context.Context, key string) ([]float32, error) {
	b, err := s.rdb.Get(ctx, key).Bytes()
	if err != nil {
		return nil, err
	}
	var vec []float32
	if err := json.Unmarshal(b, &vec); err != nil {
		return nil, fmt.Errorf("decode cached vector: %w", err)
	}
	return vec, nil
}

// SetCachedVector stores a float32 vector as JSON with a 1h TTL.
func (s *valkeyStore) SetCachedVector(ctx context.Context, key string, vec []float32) error {
	b, err := json.Marshal(vec)
	if err != nil {
		return err
	}
	return s.rdb.Set(ctx, key, b, vectorCacheTTL).Err()
}
