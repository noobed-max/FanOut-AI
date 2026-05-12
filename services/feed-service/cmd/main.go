package main

import (
	"context"
	"log"
	"net/http"
	"time"

	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/go-chi/chi/v5"

	"feed-service/internal/cache"
	"feed-service/internal/config"
	"feed-service/internal/db"
	"feed-service/internal/fanout"
	"feed-service/internal/handler"
	"feed-service/internal/kafka"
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

	// ── PostgreSQL read replica ──────────────────────────────────────────────────
	dbStore, err := db.New(ctx, cfg.DatabaseROURL)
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

	// ── Fan-out processor ────────────────────────────────────────────────────────
	fo := &fanout.Fanout{Cache: cacheStore, DB: dbStore}

	// ── Kafka consumers ──────────────────────────────────────────────────────────
	publishedC, err := kafka.NewPublishedConsumer(cfg.KafkaBrokers, fo)
	if err != nil {
		log.Fatalf("kafka published consumer: %v", err)
	}
	invalidateC, err := kafka.NewInvalidateConsumer(cfg.KafkaBrokers, fo)
	if err != nil {
		log.Fatalf("kafka invalidate consumer: %v", err)
	}
	go publishedC.Run(ctx)
	go invalidateC.Run(ctx)
	log.Println("✅ kafka consumers running")

	// ── HTTP Handler ─────────────────────────────────────────────────────────────
	h := &handler.Handler{Cache: cacheStore, DB: dbStore}

	// ── Router ───────────────────────────────────────────────────────────────────
	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Logger)
	r.Use(chimw.Recoverer)
	r.Use(chimw.Timeout(30 * time.Second))

	r.Get("/healthz/ready", h.Healthz)
	r.Get("/healthz/live", h.Healthz)
	r.Get("/feed", h.GetFeed)

	log.Printf("feed-service listening :%s", cfg.Port)
	if err := http.ListenAndServe(":"+cfg.Port, r); err != nil {
		log.Fatalf("server: %v", err)
	}
}
