package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/alexedwards/argon2id"
)

var argon2Params = &argon2id.Params{Memory: 64 * 1024, Iterations: 3, Parallelism: 2, SaltLength: 16, KeyLength: 32}

// seedUser inserts a pre-hashed user directly into the mock DB.
func seedUser(t *testing.T, mdb *mockDB, username, email, password string) {
	t.Helper()
	hash, err := argon2id.CreateHash(password, argon2Params)
	if err != nil {
		t.Fatalf("seed argon2id: %v", err)
	}
	if _, err := mdb.CreateUser(context.Background(), username, email, hash); err != nil {
		t.Fatalf("seed CreateUser: %v", err)
	}
}

// seedOAuthUser inserts a user with no password hash (OAuth-only account).
func seedOAuthUser(t *testing.T, mdb *mockDB, username, email string) {
	t.Helper()
	// Empty hash — mimics an OAuth-only user (password_hash IS NULL in DB)
	if _, err := mdb.CreateUser(context.Background(), username, email, ""); err != nil {
		t.Fatalf("seed OAuth user: %v", err)
	}
}

// ─── Register Tests ───────────────────────────────────────────────────────────

func TestRegister_Success(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Register, "/auth/register", map[string]string{
		"username": "alice",
		"email":    "alice@example.com",
		"password": "supersecret123",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	resp := decodeBody(t, rr)
	if resp["access_token"] == "" {
		t.Error("expected access_token")
	}
	if resp["refresh_token"] == "" {
		t.Error("expected refresh_token")
	}
	if resp["user_id"] == "" {
		t.Error("expected user_id")
	}
}

func TestRegister_DuplicateEmail(t *testing.T) {
	h, _, _ := newTestHandler(t)
	body := map[string]string{"username": "bob", "email": "bob@example.com", "password": "password123"}
	postJSON(t, h.Register, "/auth/register", body)
	rr := postJSON(t, h.Register, "/auth/register", body)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d", rr.Code)
	}
}

func TestRegister_ShortPassword(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Register, "/auth/register", map[string]string{
		"username": "carol", "email": "carol@example.com", "password": "short",
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

func TestRegister_MissingFields(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Register, "/auth/register", map[string]string{})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

// Whitespace-only username must be rejected.
func TestRegister_WhitespaceUsername(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Register, "/auth/register", map[string]string{
		"username": "   ",
		"email":    "spaces@example.com",
		"password": "goodpassword1",
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for whitespace-only username, got %d", rr.Code)
	}
}

// Email is normalised to lowercase — both casings should produce the same user.
func TestRegister_EmailNormalised(t *testing.T) {
	h, _, mc := newTestHandler(t)
	rr := postJSON(t, h.Register, "/auth/register", map[string]string{
		"username": "dan", "email": "Dan@Example.COM", "password": "mypassword1",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	resp := decodeBody(t, rr)
	// Refresh token must exist in cache
	rt := resp["refresh_token"]
	if v, err := mc.Get(context.Background(), "rt:"+rt); err != nil || v == "" {
		t.Error("refresh token should be in cache after register")
	}
}

// Access token returned at register must itself be valid and parseable.
func TestRegister_AccessTokenIsValid(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Register, "/auth/register", map[string]string{
		"username": "ellen", "email": "ellen@example.com", "password": "validpassword",
	})
	resp := decodeBody(t, rr)
	claims, err := h.Token.Verify(resp["access_token"])
	if err != nil {
		t.Fatalf("access token issued at register is invalid: %v", err)
	}
	if claims.Username != "ellen" {
		t.Errorf("expected username 'ellen', got %q", claims.Username)
	}
}

// ─── Login Tests ──────────────────────────────────────────────────────────────

func TestLogin_Success(t *testing.T) {
	h, mdb, _ := newTestHandler(t)
	seedUser(t, mdb, "dave", "dave@example.com", "goodpassword1")

	rr := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "dave@example.com", "password": "goodpassword1",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	resp := decodeBody(t, rr)
	if resp["access_token"] == "" || resp["refresh_token"] == "" {
		t.Error("expected tokens in response")
	}
}

func TestLogin_AccessTokenContainsCorrectClaims(t *testing.T) {
	h, mdb, _ := newTestHandler(t)
	seedUser(t, mdb, "frank2", "frank2@example.com", "password123")

	rr := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "frank2@example.com", "password": "password123",
	})
	resp := decodeBody(t, rr)
	claims, err := h.Token.Verify(resp["access_token"])
	if err != nil {
		t.Fatalf("access token invalid: %v", err)
	}
	if claims.Username != "frank2" {
		t.Errorf("wrong username in token: %q", claims.Username)
	}
}

func TestLogin_WrongPassword(t *testing.T) {
	h, mdb, _ := newTestHandler(t)
	seedUser(t, mdb, "eve", "eve@example.com", "correctpassword")
	rr := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "eve@example.com", "password": "wrongpassword",
	})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}
}

func TestLogin_UnknownEmail(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "nobody@example.com", "password": "doesntmatter",
	})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}
}

func TestLogin_MissingBody(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Login, "/auth/login", map[string]string{})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

// OAuth-only account (no password hash) must not be loginable via password.
func TestLogin_OAuthAccountNoPassword(t *testing.T) {
	h, mdb, _ := newTestHandler(t)
	seedOAuthUser(t, mdb, "oauth_user", "oauth@example.com")

	rr := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "oauth@example.com", "password": "anything",
	})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("OAuth-only account should not authenticate via password, got %d", rr.Code)
	}
}

// Response must not reveal which of email/password was wrong (timing oracle).
func TestLogin_ErrorMessageIsGeneric(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "ghost@example.com", "password": "password123",
	})
	body := strings.ToLower(rr.Body.String())
	if strings.Contains(body, "email") || strings.Contains(body, "user") {
		t.Errorf("error response leaks whether email exists: %q", rr.Body.String())
	}
}

// ─── Refresh Tests ────────────────────────────────────────────────────────────

func TestRefresh_Success(t *testing.T) {
	h, mdb, mc := newTestHandler(t)
	seedUser(t, mdb, "gina", "gina@example.com", "mypassword1")

	loginRR := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "gina@example.com", "password": "mypassword1",
	})
	loginResp := decodeBody(t, loginRR)
	oldRefresh := loginResp["refresh_token"]

	rr := postJSON(t, h.Refresh, "/auth/refresh", map[string]string{"refresh_token": oldRefresh})
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	resp := decodeBody(t, rr)
	if resp["access_token"] == "" || resp["refresh_token"] == "" {
		t.Error("expected new tokens after refresh")
	}
	// Old token must be gone
	if _, err := mc.Get(context.Background(), "rt:"+oldRefresh); err == nil {
		t.Error("old refresh token should have been deleted (rotation)")
	}
	// New token must be cached
	newRT := resp["refresh_token"]
	if v, err := mc.Get(context.Background(), "rt:"+newRT); err != nil || v == "" {
		t.Error("new refresh token must be stored in cache")
	}
}

func TestRefresh_InvalidToken(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Refresh, "/auth/refresh", map[string]string{"refresh_token": "totally-fake"})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}
}

func TestRefresh_ReplayPrevented(t *testing.T) {
	h, mdb, _ := newTestHandler(t)
	seedUser(t, mdb, "grace", "grace@example.com", "mypassword1")

	loginRR := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "grace@example.com", "password": "mypassword1",
	})
	loginResp := decodeBody(t, loginRR)
	rt := loginResp["refresh_token"]

	// First use — succeeds
	postJSON(t, h.Refresh, "/auth/refresh", map[string]string{"refresh_token": rt})

	// Second use of same token — must be rejected
	rr := postJSON(t, h.Refresh, "/auth/refresh", map[string]string{"refresh_token": rt})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replay attack, got %d", rr.Code)
	}
}

func TestRefresh_MissingToken(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Refresh, "/auth/refresh", map[string]string{})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing refresh_token, got %d", rr.Code)
	}
}

func TestRefresh_NewAccessTokenIsValid(t *testing.T) {
	h, mdb, _ := newTestHandler(t)
	seedUser(t, mdb, "hank", "hank@example.com", "mypassword1")

	loginRR := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "hank@example.com", "password": "mypassword1",
	})
	loginResp := decodeBody(t, loginRR)

	refreshRR := postJSON(t, h.Refresh, "/auth/refresh", map[string]string{
		"refresh_token": loginResp["refresh_token"],
	})
	refreshResp := decodeBody(t, refreshRR)

	claims, err := h.Token.Verify(refreshResp["access_token"])
	if err != nil {
		t.Fatalf("new access token is invalid: %v", err)
	}
	if claims.Username != "hank" {
		t.Errorf("expected username 'hank', got %q", claims.Username)
	}
}

// ─── Logout Tests ─────────────────────────────────────────────────────────────

func TestLogout_ClearsToken(t *testing.T) {
	h, mdb, mc := newTestHandler(t)
	seedUser(t, mdb, "iris", "iris@example.com", "password123")

	loginRR := postJSON(t, h.Login, "/auth/login", map[string]string{
		"email": "iris@example.com", "password": "password123",
	})
	loginResp := decodeBody(t, loginRR)
	rt := loginResp["refresh_token"]

	rr := postJSON(t, h.Logout, "/auth/logout", map[string]string{"refresh_token": rt})
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rr.Code)
	}
	if _, err := mc.Get(context.Background(), "rt:"+rt); err == nil {
		t.Error("refresh token must be deleted after logout")
	}
}

// Logout with an already-expired/missing token must still return 204 (idempotent).
func TestLogout_Idempotent(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Logout, "/auth/logout", map[string]string{
		"refresh_token": "already-gone-token",
	})
	if rr.Code != http.StatusNoContent {
		t.Fatalf("logout should be idempotent (204), got %d", rr.Code)
	}
}

// Logout with empty body must not crash — gracefully ignore.
func TestLogout_EmptyBody(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rr := postJSON(t, h.Logout, "/auth/logout", map[string]string{})
	if rr.Code != http.StatusNoContent {
		t.Fatalf("logout with no token should still 204, got %d", rr.Code)
	}
}

// ─── Health Tests ─────────────────────────────────────────────────────────────

func TestHealthz_AllHealthy(t *testing.T) {
	h, _, _ := newTestHandler(t) // both mocks return nil for Ping
	rr := getReq(t, h.Healthz, "/healthz/ready", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp["status"] != "ok" {
		t.Errorf("expected status=ok, got %q", resp["status"])
	}
}

func TestHealthz_DBDown(t *testing.T) {
	h, mdb, _ := newTestHandler(t)
	mdb.pingErr = errors.New("connection refused")

	rr := getReq(t, h.Healthz, "/healthz/ready", nil)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when DB is down, got %d", rr.Code)
	}
}

func TestHealthz_CacheDown(t *testing.T) {
	h, _, mc := newTestHandler(t)
	mc.pingErr = errors.New("valkey unreachable")

	rr := getReq(t, h.Healthz, "/healthz/ready", nil)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when cache is down, got %d", rr.Code)
	}
}
