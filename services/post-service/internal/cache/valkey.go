package cache

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	sessionKeyPrefix = "ai_session:"
	systemPromptKey  = "hermes:system_prompt"
	sessionTTL       = 30 * time.Minute
)

// Store abstracts Valkey operations for AI session management.
type Store interface {
	// GetSession returns the conversation history JSON for a user session.
	// Returns ("[]", nil) if the session does not exist (new session).
	GetSession(ctx context.Context, userID string) (string, error)
	// SetSession creates or updates the session with a sliding 30m TTL.
	SetSession(ctx context.Context, userID, historyJSON string) error
	// DelSession deletes the session immediately.
	DelSession(ctx context.Context, userID string) error
	// GetSystemPrompt retrieves the hermes:system_prompt Valkey key.
	GetSystemPrompt(ctx context.Context) (string, error)
	Ping(ctx context.Context) error
}

type valkeyStore struct {
	rdb *redis.Client
}

// New creates a Valkey-backed session Store.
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

// GetSession returns conversation history JSON.
// Returns "[]" if the key doesn't exist — callers treat as a fresh session.
func (s *valkeyStore) GetSession(ctx context.Context, userID string) (string, error) {
	key := sessionKeyPrefix + userID
	raw, err := s.rdb.Get(ctx, key).Result()
	if err == redis.Nil {
		return "[]", nil // key expired or session not started → fresh session
	}
	if err != nil {
		return "", fmt.Errorf("GetSession %s: %w", userID, err)
	}
	return raw, nil
}

// SetSession stores or refreshes the 30-minute sliding TTL.
func (s *valkeyStore) SetSession(ctx context.Context, userID, historyJSON string) error {
	key := sessionKeyPrefix + userID
	if err := s.rdb.Set(ctx, key, historyJSON, sessionTTL).Err(); err != nil {
		return fmt.Errorf("SetSession %s: %w", userID, err)
	}
	return nil
}

// DelSession removes the session key immediately.
func (s *valkeyStore) DelSession(ctx context.Context, userID string) error {
	if err := s.rdb.Del(ctx, sessionKeyPrefix+userID).Err(); err != nil {
		return fmt.Errorf("DelSession %s: %w", userID, err)
	}
	return nil
}

// GetSystemPrompt reads hermes:system_prompt from Valkey.
// Returns ("", nil) if the key is not set — callers skip prepending.
func (s *valkeyStore) GetSystemPrompt(ctx context.Context) (string, error) {
	prompt, err := s.rdb.Get(ctx, systemPromptKey).Result()
	if err == redis.Nil {
		return "", nil
	}
	return prompt, err
}
