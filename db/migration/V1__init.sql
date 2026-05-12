-- V1__init.sql — Core schema for FanOut-AI platform
-- Target: PostgreSQL 16+ (CNPG HA cluster)

CREATE EXTENSION IF NOT EXISTS "pgcrypto";

-- ─── Users ────────────────────────────────────────────────────────────────────
CREATE TABLE users (
    id             UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    username       TEXT        NOT NULL UNIQUE,
    email          TEXT        NOT NULL UNIQUE,
    password_hash  TEXT,                          -- NULL for OAuth-only accounts
    display_name   TEXT,
    avatar_url     TEXT,
    bio            TEXT,
    follower_count INT         NOT NULL DEFAULT 0,
    is_active      BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ─── Posts ────────────────────────────────────────────────────────────────────
CREATE TABLE posts (
    id           UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    author_id    UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title        TEXT        NOT NULL,
    slug         TEXT        NOT NULL UNIQUE,
    excerpt      TEXT,
    content      JSONB       NOT NULL,           -- Tiptap JSON document
    content_text TEXT,                           -- plain-text strip for FTS / CDC
    status       TEXT        NOT NULL DEFAULT 'draft'
                             CHECK (status IN ('draft','published','deleted')),
    published_at TIMESTAMPTZ,
    deleted_at   TIMESTAMPTZ,                    -- soft delete
    view_count   BIGINT      NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ─── Hashtags ─────────────────────────────────────────────────────────────────
CREATE TABLE hashtags (
    id         SERIAL      PRIMARY KEY,
    name       TEXT        NOT NULL UNIQUE,      -- lowercase, no #
    post_count INT         NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ─── Post ↔ Hashtag junction ──────────────────────────────────────────────────
CREATE TABLE post_hashtags (
    post_id    UUID NOT NULL REFERENCES posts(id)    ON DELETE CASCADE,
    hashtag_id INT  NOT NULL REFERENCES hashtags(id) ON DELETE CASCADE,
    PRIMARY KEY (post_id, hashtag_id)
);

-- ─── Follows ──────────────────────────────────────────────────────────────────
CREATE TABLE follows (
    follower_id UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    followee_id UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (follower_id, followee_id),
    CHECK (follower_id <> followee_id)
);

-- ─── Refresh tokens ──────────────────────────────────────────────────────────
CREATE TABLE refresh_tokens (
    token_hash  TEXT        PRIMARY KEY,         -- SHA-256 of raw token
    user_id     UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked     BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
