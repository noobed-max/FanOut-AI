package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"auth-service/internal/cache"
	"auth-service/internal/db"
	"auth-service/internal/handler"
	"auth-service/internal/token"
)

// ─── Mock DB Store ────────────────────────────────────────────────────────────

type mockDB struct {
	users     map[string]*db.User // keyed by email
	usersByID map[string]*db.User // keyed by id
	pingErr   error
}

func newMockDB() *mockDB {
	return &mockDB{
		users:     make(map[string]*db.User),
		usersByID: make(map[string]*db.User),
	}
}

func (m *mockDB) CreateUser(_ context.Context, username, email, passwordHash string) (string, error) {
	if _, exists := m.users[email]; exists {
		return "", errors.New("duplicate")
	}
	u := &db.User{
		ID:           "user-uuid-" + username,
		Username:     username,
		Email:        email,
		PasswordHash: passwordHash,
		IsActive:     true,
		CreatedAt:    time.Now(),
	}
	m.users[email] = u
	m.usersByID[u.ID] = u
	return u.ID, nil
}

func (m *mockDB) GetUserByEmail(_ context.Context, email string) (*db.User, error) {
	u, ok := m.users[email]
	if !ok {
		return nil, db.ErrNotFound
	}
	return u, nil
}

func (m *mockDB) GetUserByID(_ context.Context, id string) (*db.User, error) {
	u, ok := m.usersByID[id]
	if !ok {
		return nil, db.ErrNotFound
	}
	return u, nil
}

func (m *mockDB) Ping(_ context.Context) error { return m.pingErr }

// ─── Mock Cache Store ─────────────────────────────────────────────────────────

type mockCache struct {
	data    map[string]string
	pingErr error
	setErr  error
}

func newMockCache() *mockCache {
	return &mockCache{data: make(map[string]string)}
}

func (m *mockCache) Set(_ context.Context, key, value string, _ time.Duration) error {
	if m.setErr != nil {
		return m.setErr
	}
	m.data[key] = value
	return nil
}

func (m *mockCache) Get(_ context.Context, key string) (string, error) {
	v, ok := m.data[key]
	if !ok {
		return "", errCacheMiss
	}
	return v, nil
}

func (m *mockCache) Del(_ context.Context, key string) error {
	delete(m.data, key)
	return nil
}

func (m *mockCache) Ping(_ context.Context) error { return m.pingErr }

// errCacheMiss is returned for any missing key (mimics redis.Nil behaviour).
var errCacheMiss = errors.New("cache: miss")

// Compile-time interface checks.
var _ db.Store = (*mockDB)(nil)
var _ cache.Store = (*mockCache)(nil)

// ─── Test Helpers ─────────────────────────────────────────────────────────────

func newTestHandler(t *testing.T) (*handler.Handler, *mockDB, *mockCache) {
	t.Helper()
	tm, err := token.NewManagerDev(15 * time.Minute)
	if err != nil {
		t.Fatalf("NewManagerDev: %v", err)
	}
	mdb := newMockDB()
	mc := newMockCache()
	h := &handler.Handler{DB: mdb, Cache: mc, Token: tm}
	return h, mdb, mc
}

func postJSON(t *testing.T, h http.HandlerFunc, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h(rr, req)
	return rr
}

func getReq(t *testing.T, h http.HandlerFunc, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h(rr, req)
	return rr
}

// decodeBody decodes the response JSON into a map.
func decodeBody(t *testing.T, rr *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var m map[string]string
	if err := json.NewDecoder(rr.Body).Decode(&m); err != nil {
		t.Fatalf("decodeBody: %v — raw: %s", err, rr.Body.String())
	}
	return m
}
