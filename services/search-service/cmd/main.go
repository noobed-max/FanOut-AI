package main

import (
	"context"
	"log"
	"net/http"
	"time"

	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/go-chi/chi/v5"

	"search-service/internal/cache"
	"search-service/internal/config"
	"search-service/internal/embed"
	"search-service/internal/handler"
	"search-service/internal/milvus"
	"search-service/internal/opensearch"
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

	// ── Embedding client (polls Valkey for ngrok URL every 30s) ─────────────────
	embedClient := embed.New(cacheStore)

	// ── Milvus ──────────────────────────────────────────────────────────────────
	milvusClient, err := milvus.New(ctx, cfg.MilvusAddr)
	if err != nil {
		log.Fatalf("milvus init: %v", err)
	}
	for i := 0; i < 10; i++ {
		if err = milvusClient.Ping(ctx); err == nil {
			break
		}
		log.Printf("waiting for milvus (%d/10)...", i+1)
		time.Sleep(3 * time.Second)
	}
	if err != nil {
		log.Fatalf("milvus unreachable: %v", err)
	}
	log.Println("✅ milvus connected")

	// ── OpenSearch ───────────────────────────────────────────────────────────────
	osClient, err := opensearch.New(cfg.OpenSearchAddr, cfg.OpenSearchUser, cfg.OpenSearchPassword)
	if err != nil {
		log.Fatalf("opensearch init: %v", err)
	}
	for i := 0; i < 10; i++ {
		if err = osClient.Ping(ctx); err == nil {
			break
		}
		log.Printf("waiting for opensearch (%d/10)...", i+1)
		time.Sleep(3 * time.Second)
	}
	if err != nil {
		log.Fatalf("opensearch unreachable: %v", err)
	}
	log.Println("✅ opensearch connected")

	// ── HTTP Handler ─────────────────────────────────────────────────────────────
	h := &handler.Handler{
		Embed:      embedClient,
		Milvus:     milvusClient,
		OpenSearch: osClient,
	}

	// ── Router ───────────────────────────────────────────────────────────────────
	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Logger)
	r.Use(chimw.Recoverer)
	r.Use(chimw.Timeout(30 * time.Second))

	r.Get("/healthz/ready", h.Healthz)
	r.Get("/healthz/live", h.Healthz)
	r.Get("/search", h.Search)

	log.Printf("search-service listening :%s", cfg.Port)
	if err := http.ListenAndServe(":"+cfg.Port, r); err != nil {
		log.Fatalf("server: %v", err)
	}
}
