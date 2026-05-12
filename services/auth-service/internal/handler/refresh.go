package handler

import (
	"errors"
	"net/http"
	"time"

	"auth-service/internal/db"
	"auth-service/internal/token"
)

type refreshReq struct {
	RefreshToken string `json:"refresh_token"`
}

// Refresh handles POST /auth/refresh
// - Looks up old refresh token in Valkey
// - Deletes it immediately (rotation — prevents replay)
// - Issues new access token + new refresh token
func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	var req refreshReq
	if !decodeJSON(w, r, &req) {
		return
	}

	if req.RefreshToken == "" {
		writeError(w, http.StatusBadRequest, "refresh_token is required")
		return
	}

	userID, err := h.Cache.Get(r.Context(), "rt:"+req.RefreshToken)
	if err != nil {
		// Any cache miss (redis.Nil, mockCacheMiss, etc.) → 401
		writeError(w, http.StatusUnauthorized, "refresh token expired or invalid")
		return
	}

	// Rotate: delete old token immediately (single-use enforcement)
	_ = h.Cache.Del(r.Context(), "rt:"+req.RefreshToken)

	user, err := h.DB.GetUserByID(r.Context(), userID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "user not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	accessToken, err := h.Token.IssueAccessToken(user.ID, user.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to issue token")
		return
	}

	newRefresh := token.NewRefreshToken()
	if err := h.Cache.Set(r.Context(), "rt:"+newRefresh, user.ID, 30*24*time.Hour); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store session")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"access_token":  accessToken,
		"refresh_token": newRefresh,
	})
}
