package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"auth-service/internal/cache"
	"auth-service/internal/config"
	"auth-service/internal/db"
	"auth-service/internal/handler"
	"auth-service/internal/token"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

func main() {
	cfg := config.Load()
	ctx := context.Background()

	// ── Token Manager ───────────────────────────────────────────────────────────
	var tm *token.Manager
	var err error
	if cfg.DevMode {
		log.Println("⚠️  DEV_MODE=true — generating in-memory RSA keypair (not safe for production)")
		tm, err = token.NewManagerDev(cfg.JWTAccessTTL)
	} else {
		// In prod, OpenBao agent sidecar writes the key to /vault/secrets/jwt_private_key
		tm, err = token.NewManagerFromFile("/vault/secrets/jwt_private_key", cfg.JWTAccessTTL)
	}
	if err != nil {
		log.Fatalf("failed to initialise token manager: %v", err)
	}

	// ── Database ────────────────────────────────────────────────────────────────
	store, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("failed to connect to postgres: %v", err)
	}

	// Retry ping — pgBouncer may not be ready immediately
	for i := 0; i < 10; i++ {
		if err = store.Ping(ctx); err == nil {
			break
		}
		log.Printf("waiting for postgres... (%d/10)", i+1)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		log.Fatalf("postgres unreachable: %v", err)
	}
	log.Println("✅ postgres connected")

	// ── Cache (Valkey) ──────────────────────────────────────────────────────────
	cacheStore := cache.New(cfg.ValkeyAddr, cfg.ValkeyPassword)
	if err = cacheStore.Ping(ctx); err != nil {
		log.Fatalf("valkey unreachable: %v", err)
	}
	log.Println("✅ valkey connected")

	// ── Handler ─────────────────────────────────────────────────────────────────
	h := &handler.Handler{
		DB:    store,
		Cache: cacheStore,
		Token: tm,
	}

	// ── Router ──────────────────────────────────────────────────────────────────
	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Logger)
	r.Use(chimw.Recoverer)
	r.Use(chimw.Timeout(30 * time.Second))

	// Health (no auth)
	r.Get("/healthz/ready", h.Healthz)
	r.Get("/healthz/live", h.Healthz)

	// Auth routes (no auth middleware — these ARE the auth endpoints)
	r.Post("/auth/register", h.Register)
	r.Post("/auth/login", h.Login)
	r.Post("/auth/refresh", h.Refresh)
	r.Post("/auth/logout", h.Logout)

	log.Printf("auth-service listening on :%s", cfg.Port)
	if err := http.ListenAndServe(":"+cfg.Port, r); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
