package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"post-service/internal/model"
)

// Store is the interface for all database operations.
// All handlers depend on this interface, making tests straightforward.
type Store interface {
	CreatePost(ctx context.Context, p CreatePostParams) (*model.Post, error)
	GetPostBySlug(ctx context.Context, slug string) (*model.Post, error)
	GetPostByID(ctx context.Context, id string) (*model.Post, error)
	UpdatePost(ctx context.Context, id, authorID string, p UpdatePostParams) (*model.Post, error)
	SoftDeletePost(ctx context.Context, id, authorID string) error
	UpsertHashtags(ctx context.Context, postID string, names []string) error
	GetHashtagsByPostID(ctx context.Context, postID string) ([]string, error)
	IsAuthorCelebrity(ctx context.Context, authorID string) (bool, error)
	Ping(ctx context.Context) error
}

// CreatePostParams holds all fields required to insert a new post.
type CreatePostParams struct {
	AuthorID    string
	Title       string
	Slug        string
	Excerpt     string
	Content     map[string]interface{}
	ContentText string
	Status      string
	PublishedAt *time.Time
}

// UpdatePostParams holds optional patch fields — nil pointer = no change.
type UpdatePostParams struct {
	Title       *string
	Excerpt     *string
	Content     map[string]interface{}
	ContentText *string
	Status      *string
	PublishedAt *time.Time
}

// pgStore wraps pgxpool.Pool and implements Store.
type pgStore struct {
	pool *pgxpool.Pool
}

// New opens a connection pool. Call once at startup.
func New(ctx context.Context, databaseURL string) (Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 20
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &pgStore{pool: pool}, nil
}

func (s *pgStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// ─── Create ───────────────────────────────────────────────────────────────────

func (s *pgStore) CreatePost(ctx context.Context, p CreatePostParams) (*model.Post, error) {
	contentJSON, err := json.Marshal(p.Content)
	if err != nil {
		return nil, err
	}
	const q = `
		INSERT INTO posts (author_id, title, slug, excerpt, content, content_text, status, published_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8)
		RETURNING id, author_id, title, slug, COALESCE(excerpt,''),
		          content, COALESCE(content_text,''), status,
		          published_at, view_count, created_at, updated_at`

	row := s.pool.QueryRow(ctx, q,
		p.AuthorID, p.Title, p.Slug, p.Excerpt,
		contentJSON, p.ContentText, p.Status, p.PublishedAt,
	)
	return scanPost(row)
}

// ─── Read ─────────────────────────────────────────────────────────────────────

func (s *pgStore) GetPostBySlug(ctx context.Context, slug string) (*model.Post, error) {
	const q = `
		SELECT id, author_id, title, slug, COALESCE(excerpt,''),
		       content, COALESCE(content_text,''), status,
		       published_at, view_count, created_at, updated_at
		  FROM posts
		 WHERE slug = $1 AND status != 'deleted'`

	return scanPost(s.pool.QueryRow(ctx, q, slug))
}

func (s *pgStore) GetPostByID(ctx context.Context, id string) (*model.Post, error) {
	const q = `
		SELECT id, author_id, title, slug, COALESCE(excerpt,''),
		       content, COALESCE(content_text,''), status,
		       published_at, view_count, created_at, updated_at
		  FROM posts
		 WHERE id = $1 AND status != 'deleted'`

	return scanPost(s.pool.QueryRow(ctx, q, id))
}

// ─── Update ───────────────────────────────────────────────────────────────────

func (s *pgStore) UpdatePost(ctx context.Context, id, authorID string, p UpdatePostParams) (*model.Post, error) {
	// Build SET clause dynamically based on which fields are provided.
	// This avoids overwriting fields not included in the PATCH body.
	setClauses := "updated_at = now()"
	args := []interface{}{id, authorID}
	argN := 3

	appendArg := func(clause string, val interface{}) {
		setClauses += ", " + clause
		args = append(args, val)
		argN++
	}

	if p.Title != nil {
		appendArg("title = $"+itoa(argN), *p.Title)
	}
	if p.Excerpt != nil {
		appendArg("excerpt = $"+itoa(argN), *p.Excerpt)
	}
	if p.Content != nil {
		contentJSON, _ := json.Marshal(p.Content)
		appendArg("content = $"+itoa(argN)+"::jsonb", contentJSON)
	}
	if p.ContentText != nil {
		appendArg("content_text = $"+itoa(argN), *p.ContentText)
	}
	if p.Status != nil {
		appendArg("status = $"+itoa(argN), *p.Status)
	}
	if p.PublishedAt != nil {
		appendArg("published_at = $"+itoa(argN), *p.PublishedAt)
	}

	q := `UPDATE posts SET ` + setClauses + `
		WHERE id = $1 AND author_id = $2 AND status != 'deleted'
		RETURNING id, author_id, title, slug, COALESCE(excerpt,''),
		          content, COALESCE(content_text,''), status,
		          published_at, view_count, created_at, updated_at`

	return scanPost(s.pool.QueryRow(ctx, q, args...))
}

// ─── Delete ───────────────────────────────────────────────────────────────────

func (s *pgStore) SoftDeletePost(ctx context.Context, id, authorID string) error {
	const q = `
		UPDATE posts
		   SET status = 'deleted', deleted_at = now(), updated_at = now()
		 WHERE id = $1 AND author_id = $2 AND status != 'deleted'`

	tag, err := s.pool.Exec(ctx, q, id, authorID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── Hashtags ─────────────────────────────────────────────────────────────────

func (s *pgStore) UpsertHashtags(ctx context.Context, postID string, names []string) error {
	for _, name := range names {
		var tagID int
		err := s.pool.QueryRow(ctx, `
			INSERT INTO hashtags (name) VALUES ($1)
			ON CONFLICT (name) DO UPDATE SET post_count = hashtags.post_count + 1
			RETURNING id`, name).Scan(&tagID)
		if err != nil {
			return err
		}
		_, err = s.pool.Exec(ctx, `
			INSERT INTO post_hashtags (post_id, hashtag_id) VALUES ($1, $2)
			ON CONFLICT DO NOTHING`, postID, tagID)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *pgStore) GetHashtagsByPostID(ctx context.Context, postID string) ([]string, error) {
	const q = `
		SELECT h.name
		  FROM hashtags h
		  JOIN post_hashtags ph ON ph.hashtag_id = h.id
		 WHERE ph.post_id = $1`

	rows, err := s.pool.Query(ctx, q, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tags []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	return tags, rows.Err()
}

// ─── Celebrity Check ──────────────────────────────────────────────────────────

func (s *pgStore) IsAuthorCelebrity(ctx context.Context, authorID string) (bool, error) {
	var count int
	err := s.pool.QueryRow(ctx,
		`SELECT follower_count FROM users WHERE id = $1`, authorID,
	).Scan(&count)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return count > 10000, nil
}

// ─── Helpers ──────────────────────────────────────────────────────────────────

// scanPost reads a post row from any pgx.Row query.
func scanPost(row pgx.Row) (*model.Post, error) {
	p := &model.Post{}
	var contentRaw []byte
	var publishedAt *time.Time

	err := row.Scan(
		&p.ID, &p.AuthorID, &p.Title, &p.Slug, &p.Excerpt,
		&contentRaw, &p.ContentText, &p.Status,
		&publishedAt, &p.ViewCount, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	if err := json.Unmarshal(contentRaw, &p.Content); err != nil {
		return nil, err
	}
	p.PublishedAt = publishedAt
	return p, nil
}

// ErrNotFound is returned when a query matches no rows.
var ErrNotFound = errors.New("not found")

// itoa converts an int to its decimal string representation.
// Avoids importing strconv for a single use case.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := make([]byte, 0, 3)
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
