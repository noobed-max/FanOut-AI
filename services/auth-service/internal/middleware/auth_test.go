package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"auth-service/internal/middleware"
	"auth-service/internal/token"
)

// sentinelHandler is a downstream handler that records whether it was called.
func sentinelHandler(called *bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*called = true
		w.WriteHeader(http.StatusOK)
	}
}

func newManager(t *testing.T) *token.Manager {
	t.Helper()
	tm, err := token.NewManagerDev(15 * time.Minute)
	if err != nil {
		t.Fatalf("NewManagerDev: %v", err)
	}
	return tm
}

func makeRequest(method, path, authHeader string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	return req
}

// ─── Auth Middleware Tests ─────────────────────────────────────────────────────

func TestAuth_ValidToken_PassesThrough(t *testing.T) {
	tm := newManager(t)
	tok, _ := tm.IssueAccessToken("user-123", "alice")

	called := false
	handler := middleware.Auth(tm)(sentinelHandler(&called))

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, makeRequest(http.MethodGet, "/protected", "Bearer "+tok))

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	if !called {
		t.Error("downstream handler was not called for valid token")
	}
}

func TestAuth_ValidToken_InjectsUserID(t *testing.T) {
	tm := newManager(t)
	tok, _ := tm.IssueAccessToken("user-abc", "bob")

	var gotUserID string
	capturingHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUserID = middleware.UserIDFromCtx(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	handler := middleware.Auth(tm)(capturingHandler)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, makeRequest(http.MethodGet, "/protected", "Bearer "+tok))

	if gotUserID != "user-abc" {
		t.Errorf("expected userID='user-abc' in context, got %q", gotUserID)
	}
}

func TestAuth_ValidToken_SetsXUserIDHeader(t *testing.T) {
	tm := newManager(t)
	tok, _ := tm.IssueAccessToken("user-xyz", "carol")

	var gotHeader string
	capturingHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-User-ID")
		w.WriteHeader(http.StatusOK)
	})

	handler := middleware.Auth(tm)(capturingHandler)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, makeRequest(http.MethodGet, "/protected", "Bearer "+tok))

	if gotHeader != "user-xyz" {
		t.Errorf("expected X-User-ID='user-xyz', got %q", gotHeader)
	}
}

func TestAuth_MissingHeader_Returns401(t *testing.T) {
	tm := newManager(t)
	called := false
	handler := middleware.Auth(tm)(sentinelHandler(&called))

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, makeRequest(http.MethodGet, "/protected", ""))

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing Authorization header, got %d", rr.Code)
	}
	if called {
		t.Error("downstream handler must not be called without auth")
	}
}

func TestAuth_MalformedHeader_NoBearerPrefix(t *testing.T) {
	tm := newManager(t)
	tok, _ := tm.IssueAccessToken("user-1", "dave")

	called := false
	handler := middleware.Auth(tm)(sentinelHandler(&called))
	rr := httptest.NewRecorder()
	// "Token" instead of "Bearer"
	handler.ServeHTTP(rr, makeRequest(http.MethodGet, "/protected", "Token "+tok))

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for non-Bearer scheme, got %d", rr.Code)
	}
}

func TestAuth_MalformedHeader_JustBearerWord(t *testing.T) {
	tm := newManager(t)
	called := false
	handler := middleware.Auth(tm)(sentinelHandler(&called))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, makeRequest(http.MethodGet, "/protected", "Bearer"))

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for 'Bearer' with no token, got %d", rr.Code)
	}
}

func TestAuth_TamperedToken_Returns401(t *testing.T) {
	tm := newManager(t)
	tok, _ := tm.IssueAccessToken("user-1", "eve")

	// Corrupt the signature (last 10 chars replaced with 'x')
	if len(tok) > 10 {
		tampered := tok[:len(tok)-10] + "xxxxxxxxxx"
		called := false
		handler := middleware.Auth(tm)(sentinelHandler(&called))
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, makeRequest(http.MethodGet, "/protected", "Bearer "+tampered))
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for tampered token, got %d", rr.Code)
		}
	}
}

func TestAuth_TokenSignedByDifferentKey_Returns401(t *testing.T) {
	// Two independent managers have different RSA keys
	tm1 := newManager(t)
	tm2 := newManager(t)

	// Sign with key 1
	tok, _ := tm1.IssueAccessToken("user-1", "frank")

	// Verify with key 2 — must reject
	called := false
	handler := middleware.Auth(tm2)(sentinelHandler(&called))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, makeRequest(http.MethodGet, "/protected", "Bearer "+tok))

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when token signed by different key, got %d", rr.Code)
	}
	if called {
		t.Error("downstream must not be called for cross-key token")
	}
}

func TestAuth_RandomString_Returns401(t *testing.T) {
	tm := newManager(t)
	called := false
	handler := middleware.Auth(tm)(sentinelHandler(&called))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, makeRequest(http.MethodGet, "/protected", "Bearer notavalidjwtatall"))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for random string token, got %d", rr.Code)
	}
}
