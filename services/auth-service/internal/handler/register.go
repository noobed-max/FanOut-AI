package handler

import (
	"net/http"
	"strings"
	"time"

	"auth-service/internal/token"

	"github.com/alexedwards/argon2id"
)

type registerReq struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// Register handles POST /auth/register
// - Validates input
// - Hashes password with Argon2id (time=3, mem=64MB, threads=2)
// - Stores user in PostgreSQL
// - Issues RS256 JWT access token + UUID refresh token stored in Valkey
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	var req registerReq
	if !decodeJSON(w, r, &req) {
		return
	}

	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(strings.ToLower(req.Email))

	if req.Username == "" || req.Email == "" || len(req.Password) < 8 {
		writeError(w, http.StatusBadRequest, "username, email and password (min 8 chars) are required")
		return
	}

	params := &argon2id.Params{
		Memory:      64 * 1024, // 64 MB — matches build guide spec
		Iterations:  3,
		Parallelism: 2,
		SaltLength:  16,
		KeyLength:   32,
	}
	hash, err := argon2id.CreateHash(req.Password, params)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}

	userID, err := h.DB.CreateUser(r.Context(), req.Username, req.Email, hash)
	if err != nil {
		// Unique constraint violation → 409
		writeError(w, http.StatusConflict, "username or email already taken")
		return
	}

	accessToken, err := h.Token.IssueAccessToken(userID, req.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to issue token")
		return
	}

	refreshToken := token.NewRefreshToken()
	if err := h.Cache.Set(r.Context(), "rt:"+refreshToken, userID, 30*24*time.Hour); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store session")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]string{
		"access_token":  accessToken,
		"refresh_token": refreshToken,
		"user_id":       userID,
	})
}
