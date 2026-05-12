package handler

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"feed-service/internal/model"
)

const (
	defaultLimit = 20
	maxLimit     = 50
	celebPullN   = 5 // recent posts per celebrity to pull per request
	globalN      = 5 // trending posts to inject
)

// GetFeed handles GET /feed
//
// 7-step read path:
//  1. Get personal feed from Valkey (ZREVRANGEBYSCORE feed:{uid})
//     → cold start: trigger async reconstruction, serve global feed
//  2. Get celebrity follows, then pull each celeb's author:{aid}:posts
//  3. Get global trending (feed:global)
//  4. In-memory merge + dedup
//  5. Valkey pipeline 2: hydrate post metadata (HGETALL post:{pid}:meta)
//  6. PostgreSQL fallback for cache misses
//  7. Sort by publishedAt desc, build next_cursor, return JSON
func (h *Handler) GetFeed(w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get("X-User-ID")
	if userID == "" {
		writeError(w, http.StatusBadRequest, "X-User-ID header is required")
		return
	}

	// Parse limit (1–50, default 20)
	limit := defaultLimit
	if ls := r.URL.Query().Get("limit"); ls != "" {
		if n, err := strconv.Atoi(ls); err == nil && n > 0 {
			if n > maxLimit {
				n = maxLimit
			}
			limit = n
		}
	}

	// Parse cursor — defaults to now (returns most recent posts)
	cursorTS := time.Now().UnixMilli()
	if cs := r.URL.Query().Get("cursor"); cs != "" {
		// cursor format: "{timestamp}:{postID}" — we only use the timestamp part
		if ts, err := strconv.ParseInt(splitCursor(cs), 10, 64); err == nil {
			cursorTS = ts
		}
	}

	ctx := r.Context()

	// ── Step 1+2+3: Valkey Pipeline (all reads in parallel) ──────────────────

	// Step 1: Personal feed
	personalIDs, err := h.Cache.GetPersonalFeed(ctx, userID, cursorTS, limit)
	if err != nil || len(personalIDs) == 0 {
		// Cold start — reconstruct in background, serve global feed immediately
		go h.reconstructFeedAsync(userID)
		personalIDs, _ = h.Cache.GetGlobalFeed(ctx, cursorTS, limit)
	}

	// Step 2: Celebrity pull
	celebIDs := h.pullCelebPosts(ctx, userID, cursorTS)

	// Step 3: Global trending
	globalIDs, _ := h.Cache.GetGlobalFeed(ctx, cursorTS, globalN)

	// ── Step 4: Merge + dedup ─────────────────────────────────────────────────
	merged := dedup(append(append(personalIDs, celebIDs...), globalIDs...))
	if len(merged) > limit {
		merged = merged[:limit]
	}

	// ── Step 5: Valkey Pipeline 2 — Hydrate post metadata ────────────────────
	posts, misses := h.Cache.HydratePosts(ctx, merged)

	// ── Step 6: PostgreSQL fallback for cache misses ──────────────────────────
	if len(misses) > 0 {
		fetched, err := h.DB.FetchPostMeta(ctx, misses)
		if err == nil {
			for _, pm := range fetched {
				// Warm cache async so this request isn't blocked
				go h.Cache.SetPostMeta(context.Background(), pm) //nolint:errcheck
				posts = append(posts, pm)
			}
		}
	}

	// ── Step 7: Sort + build cursor ───────────────────────────────────────────
	sort.Slice(posts, func(i, j int) bool {
		return posts[i].PublishedAt > posts[j].PublishedAt
	})

	var nextCursor string
	if len(posts) > 0 {
		last := posts[len(posts)-1]
		// Subtract 1ms so the next page starts strictly after this post
		nextCursor = fmt.Sprintf("%d:%s", last.PublishedAt-1, last.PostID)
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"posts":       posts,
		"next_cursor": nextCursor,
	})
}

// pullCelebPosts fetches recent posts from all celebrities the user follows.
// Uses a pipeline batch — one round-trip regardless of how many celebrities.
func (h *Handler) pullCelebPosts(ctx context.Context, userID string, cursorTS int64) []string {
	celebs, err := h.Cache.GetCelebFollows(ctx, userID)
	if err != nil || len(celebs) == 0 {
		return nil
	}
	var ids []string
	for _, aid := range celebs {
		posts, _ := h.Cache.GetAuthorPosts(ctx, aid, cursorTS, celebPullN)
		ids = append(ids, posts...)
	}
	return ids
}

// reconstructFeedAsync triggers cold-start feed reconstruction in a background goroutine.
// Uses a fresh background context since the request context may be cancelled.
func (h *Handler) reconstructFeedAsync(userID string) {
	ctx := context.Background()
	entries, err := h.DB.ReconstructFeed(ctx, userID)
	if err != nil {
		return
	}
	for _, e := range entries {
		h.Cache.AddToFeed(ctx, userID, e.PostID, e.Score) //nolint:errcheck
	}
}

// splitCursor extracts the timestamp portion from a "ts:postID" cursor string.
func splitCursor(cursor string) string {
	for i, c := range cursor {
		if c == ':' {
			return cursor[:i]
		}
	}
	return cursor
}

// TestSplitCursor exposes splitCursor for testing.
var TestSplitCursor = splitCursor

// FeedResponse is the JSON response shape for GET /feed.
// Exported so tests can decode into it directly.
type FeedResponse struct {
	Posts      []model.PostMeta `json:"posts"`
	NextCursor string           `json:"next_cursor"`
}
