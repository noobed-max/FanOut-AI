package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// User represents a row in the users table.
type User struct {
	ID           string
	Username     string
	Email        string
	PasswordHash string
	DisplayName  string
	IsActive     bool
	CreatedAt    time.Time
}

// Store is the interface all DB operations go through.
// Using an interface makes handler unit-testing straightforward (swap for mock).
type Store interface {
	CreateUser(ctx context.Context, username, email, passwordHash string) (string, error)
	GetUserByEmail(ctx context.Context, email string) (*User, error)
	GetUserByID(ctx context.Context, id string) (*User, error)
	Ping(ctx context.Context) error
}

// pgStore wraps a pgxpool.Pool and implements Store.
type pgStore struct {
	pool *pgxpool.Pool
}

// New opens a pgx connection pool. Call once at startup.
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

// CreateUser inserts a new user and returns the generated UUID.
func (s *pgStore) CreateUser(ctx context.Context, username, email, passwordHash string) (string, error) {
	const q = `
		INSERT INTO users (username, email, password_hash)
		VALUES ($1, $2, $3)
		RETURNING id`

	var id string
	err := s.pool.QueryRow(ctx, q, username, email, passwordHash).Scan(&id)
	if err != nil {
		return "", err
	}
	return id, nil
}

// GetUserByEmail retrieves a user by email for login.
func (s *pgStore) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	const q = `
		SELECT id, username, email, COALESCE(password_hash,''), display_name, is_active, created_at
		FROM users
		WHERE email = $1 AND is_active = TRUE
		LIMIT 1`

	u := &User{}
	var display *string
	err := s.pool.QueryRow(ctx, q, email).Scan(
		&u.ID, &u.Username, &u.Email, &u.PasswordHash,
		&display, &u.IsActive, &u.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if display != nil {
		u.DisplayName = *display
	}
	return u, nil
}

// GetUserByID retrieves a user by UUID — used by the refresh handler.
func (s *pgStore) GetUserByID(ctx context.Context, id string) (*User, error) {
	const q = `
		SELECT id, username, email, COALESCE(password_hash,''), display_name, is_active, created_at
		FROM users
		WHERE id = $1 AND is_active = TRUE
		LIMIT 1`

	u := &User{}
	var display *string
	err := s.pool.QueryRow(ctx, q, id).Scan(
		&u.ID, &u.Username, &u.Email, &u.PasswordHash,
		&display, &u.IsActive, &u.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if display != nil {
		u.DisplayName = *display
	}
	return u, nil
}

// ErrNotFound is returned when a query matches no rows.
var ErrNotFound = errors.New("not found")
