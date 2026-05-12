package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"embedding-client/internal/cache"
	"embedding-client/internal/config"
	"embedding-client/internal/embed"
	kafkaconsumer "embedding-client/internal/kafka"
	"embedding-client/internal/milvus"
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
		log.Printf("[startup] waiting for valkey (%d/10)...", i+1)
		time.Sleep(2 * time.Second)
	}
	if err := cacheStore.Ping(ctx); err != nil {
		log.Fatalf("[startup] valkey unreachable: %v", err)
	}
	log.Println("[startup] ✅ valkey connected")

	// ── Embedding client (30s endpoint poll from Valkey) ─────────────────────────
	// Note: initial endpoint may be empty if Colab hasn't started yet.
	// TF-IDF fallback ensures writes don't stop — endpoint self-heals in ≤30s.
	embedClient := embed.New(cacheStore)
	log.Printf("[startup] ✅ embed client ready (endpoint=%q)", embedClient.CurrentEndpoint())

	// ── Milvus ──────────────────────────────────────────────────────────────────
	milvusWriter, err := milvus.New(ctx, cfg.MilvusAddr)
	if err != nil {
		log.Fatalf("[startup] milvus init: %v", err)
	}
	for i := 0; i < 10; i++ {
		if err = milvusWriter.Ping(ctx); err == nil {
			break
		}
		log.Printf("[startup] waiting for milvus (%d/10)...", i+1)
		time.Sleep(3 * time.Second)
	}
	if err != nil {
		log.Fatalf("[startup] milvus unreachable: %v", err)
	}
	log.Println("[startup] ✅ milvus connected")

	// ── Kafka consumers ──────────────────────────────────────────────────────────
	publishedC, err := kafkaconsumer.NewPublishedConsumer(cfg.KafkaBrokers, embedClient, milvusWriter)
	if err != nil {
		log.Fatalf("[startup] published consumer init: %v", err)
	}
	requestedC, err := kafkaconsumer.NewRequestedConsumer(cfg.KafkaBrokers, embedClient)
	if err != nil {
		log.Fatalf("[startup] requested consumer init: %v", err)
	}
	go publishedC.Run(ctx)
	go requestedC.Run(ctx)
	log.Println("[startup] ✅ kafka consumers running")

	// ── Minimal HTTP health server ────────────────────────────────────────────────
	// Allows Kubernetes readiness/liveness probes.
	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.Recoverer)

	r.Get("/healthz/ready", func(w http.ResponseWriter, r *http.Request) {
		if err := milvusWriter.Ping(r.Context()); err != nil {
			log.Printf("[health] milvus unhealthy: %v", err)
			http.Error(w, `{"status":"degraded","milvus":"`+err.Error()+`"}`, http.StatusServiceUnavailable)
			return
		}
		if err := cacheStore.Ping(r.Context()); err != nil {
			log.Printf("[health] valkey unhealthy: %v", err)
			http.Error(w, `{"status":"degraded","valkey":"`+err.Error()+`"}`, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok","embed_endpoint":"` + embedClient.CurrentEndpoint() + `"}`)) //nolint:errcheck
	})
	r.Get("/healthz/live", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"status":"ok"}`)) //nolint:errcheck
	})

	log.Printf("[startup] embedding-client listening :%s", cfg.Port)
	if err := http.ListenAndServe(":"+cfg.Port, r); err != nil {
		log.Fatalf("[startup] server: %v", err)
	}
}
