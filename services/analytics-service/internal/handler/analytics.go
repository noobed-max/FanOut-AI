package handler

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

const defaultTrendingLimit = 20

// GetPostStats handles GET /analytics/post/{id}
//
// Returns per-post statistics from the post_stats materialized view, overlaid
// with the live Valkey INCR counter (which may be ahead of the 60s refresh).
func (h *Handler) GetPostStats(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		http.Error(w, "post id is required", http.StatusBadRequest)
		return
	}

	ctx := r.Context()

	// Query mat. view (read-replica)
	stat, err := h.DB.GetPostStat(ctx, id)
	if err != nil {
		http.Error(w, "post not found", http.StatusNotFound)
		return
	}

	// Overlay live Valkey view counter — may be ahead of 60s mat. view refresh
	liveViews, _ := h.Cache.GetViewCount(ctx, id)
	if liveViews > stat.ViewCount {
		stat.ViewCount = liveViews
	}

	// HyperLogLog unique visitor count for today
	uniqueToday, _ := h.Cache.UniqueVisitorCount(ctx, id)

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"post":         stat,
		"unique_today": uniqueToday,
	})
}

// GetTrendingHashtags handles GET /analytics/trending/hashtags?limit=N
//
// Returns top-N hashtags from the hashtag_trending materialized view (last 24h).
func (h *Handler) GetTrendingHashtags(w http.ResponseWriter, r *http.Request) {
	limit := defaultTrendingLimit
	if ls := r.URL.Query().Get("limit"); ls != "" {
		if n, err := strconv.Atoi(ls); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}

	tags, err := h.DB.GetTrendingHashtags(r.Context(), limit)
	if err != nil {
		http.Error(w, "database error", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"hashtags": tags,
		"window":   "24h",
	})
}
