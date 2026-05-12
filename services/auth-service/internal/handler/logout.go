package handler

import "net/http"

type logoutReq struct {
	RefreshToken string `json:"refresh_token"`
}

// Logout handles POST /auth/logout
// Deletes the refresh token from Valkey — token is immediately dead.
// The short-lived access token (15min) will expire on its own.
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	var req logoutReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.RefreshToken != "" {
		_ = h.Cache.Del(r.Context(), "rt:"+req.RefreshToken)
	}
	w.WriteHeader(http.StatusNoContent)
}
