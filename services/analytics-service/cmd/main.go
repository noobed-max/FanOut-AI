package main

import (
	"context"
	"log"
	"net/http"
	"time"

	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/go-chi/chi/v5"

	"analytics-service/internal/cache"
	"analytics-service/internal/config"
	"analytics-service/internal/db"
	"analytics-service/internal/handler"
	"analytics-service/internal/kafka"
)

func main() {
	cfg := config.Load()
	ctx := context.Background()

	// ── Valkey ──────────────────────────────────────────────────────────────────
	cacheStore := cache.New(cfg.ValkeyAddr, cfg.ValkeyPassword)
	for i := 0; i < 10; i++ {
		if err := cacheStore.Ping(ctx); err == nil {
			break
		}
		log.Printf("waiting for valkey (%d/10)...", i+1)
		time.Sleep(2 * time.Second)
	}
	log.Println("✅ valkey connected")

	// ── PostgreSQL ───────────────────────────────────────────────────────────────
	dbStore, err := db.New(ctx, cfg.DatabaseURL, cfg.DatabaseROURL)
	if err != nil {
		log.Fatalf("db init: %v", err)
	}
	for i := 0; i < 10; i++ {
		if err = dbStore.Ping(ctx); err == nil {
			break
		}
		log.Printf("waiting for postgres (%d/10)...", i+1)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		log.Fatalf("postgres unreachable: %v", err)
	}
	log.Println("✅ postgres connected")

	// ── Mat. view refresher (goroutine, every 60s) ────────────────────────────────
	db.StartMatViewRefresher(ctx, dbStore)
	log.Println("✅ mat. view refresher started")

	// ── Kafka consumers ──────────────────────────────────────────────────────────
	viewedC, err := kafka.NewViewedConsumer(cfg.KafkaBrokers, cacheStore, dbStore)
	if err != nil {
		log.Fatalf("kafka viewed consumer: %v", err)
	}
	publishedC, err := kafka.NewPublishedConsumer(cfg.KafkaBrokers, dbStore)
	if err != nil {
		log.Fatalf("kafka published consumer: %v", err)
	}
	go viewedC.Run(ctx)
	go publishedC.Run(ctx)
	log.Println("✅ kafka consumers running")

	// ── HTTP Handler ─────────────────────────────────────────────────────────────
	h := &handler.Handler{DB: dbStore, Cache: cacheStore}

	// ── Router ───────────────────────────────────────────────────────────────────
	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Logger)
	r.Use(chimw.Recoverer)
	r.Use(chimw.Timeout(30 * time.Second))

	r.Get("/healthz/ready", h.Healthz)
	r.Get("/healthz/live", h.Healthz)
	r.Get("/analytics/post/{id}", h.GetPostStats)
	r.Get("/analytics/trending/hashtags", h.GetTrendingHashtags)

	log.Printf("analytics-service listening :%s", cfg.Port)
	if err := http.ListenAndServe(":"+cfg.Port, r); err != nil {
		log.Fatalf("server: %v", err)
	}
}
