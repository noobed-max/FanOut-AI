-- V3__analytics_views.sql
-- Materialized views for analytics-service.
-- Run by Flyway after V1__init.sql and V2__*.sql.
-- REFRESH runs every 60s via StartMatViewRefresher goroutine.
-- CONCURRENTLY requires the unique indexes below — reads are never blocked.

-- Per-post statistics from the posts + post_hashtags join
CREATE MATERIALIZED VIEW post_stats AS
SELECT
    p.id                                         AS post_id,
    p.author_id,
    p.title,
    p.slug,
    p.view_count,
    p.published_at,
    COUNT(DISTINCT ph.hashtag_id)                AS hashtag_count,
    EXTRACT(EPOCH FROM (now() - p.published_at)) AS age_seconds
FROM posts p
LEFT JOIN post_hashtags ph ON ph.post_id = p.id
WHERE p.status = 'published'
GROUP BY p.id
WITH DATA;

-- Unique index required for REFRESH MATERIALIZED VIEW CONCURRENTLY
CREATE UNIQUE INDEX ON post_stats(post_id);

-- Hashtag trending: post count per hashtag in last 24h
CREATE MATERIALIZED VIEW hashtag_trending AS
SELECT
    h.id,
    h.name,
    COUNT(ph.post_id) AS recent_post_count
FROM hashtags h
JOIN post_hashtags ph ON ph.hashtag_id = h.id
JOIN posts p ON p.id = ph.post_id
WHERE p.published_at > now() - interval '24 hours'
  AND p.status = 'published'
GROUP BY h.id, h.name
ORDER BY recent_post_count DESC
WITH DATA;

CREATE UNIQUE INDEX ON hashtag_trending(id);
