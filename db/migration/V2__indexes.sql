-- V2__indexes.sql — Performance indexes for all tables

-- posts
CREATE INDEX idx_posts_author_id      ON posts(author_id);
CREATE INDEX idx_posts_status         ON posts(status);
CREATE INDEX idx_posts_published_at   ON posts(published_at DESC) WHERE status = 'published';
CREATE INDEX idx_posts_slug           ON posts(slug);
CREATE INDEX idx_posts_content_fts    ON posts USING GIN (to_tsvector('english', content_text));
CREATE INDEX idx_posts_content_jsonb  ON posts USING GIN (content);

-- follows
CREATE INDEX idx_follows_follower     ON follows(follower_id);
CREATE INDEX idx_follows_followee     ON follows(followee_id);

-- post_hashtags
CREATE INDEX idx_post_hashtags_tag    ON post_hashtags(hashtag_id);

-- refresh_tokens
CREATE INDEX idx_refresh_user         ON refresh_tokens(user_id);
CREATE INDEX idx_refresh_expires      ON refresh_tokens(expires_at);

-- users (btree on unique columns for fast lookups)
CREATE INDEX idx_users_username       ON users(username);
CREATE INDEX idx_users_email          ON users(email);
