package main

import (
	"context"
	"log"
	"net/http"
	"time"

	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/go-chi/chi/v5"

	"post-service/internal/config"
	"post-service/internal/db"
	"post-service/internal/handler"
	"post-service/internal/kafka"
	s3store "post-service/internal/s3"
)

func main() {
	cfg := config.Load()
	ctx := context.Background()

	// ── Database ────────────────────────────────────────────────────────────────
	store, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("db init: %v", err)
	}
	// Retry ping — pgBouncer may take a moment to be ready
	for i := 0; i < 10; i++ {
		if err = store.Ping(ctx); err == nil {
			break
		}
		log.Printf("waiting for postgres (%d/10)...", i+1)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		log.Fatalf("postgres unreachable: %v", err)
	}
	log.Println("✅ postgres connected")

	// ── Kafka ───────────────────────────────────────────────────────────────────
	producer, err := kafka.New(cfg.KafkaBrokers)
	if err != nil {
		log.Fatalf("kafka init: %v", err)
	}
	defer producer.Close()
	log.Println("✅ kafka connected")

	// ── Garage S3 ───────────────────────────────────────────────────────────────
	media, err := s3store.New(ctx,
		cfg.GarageEndpoint,
		cfg.GarageAccessKey,
		cfg.GarageSecretKey,
		cfg.GarageRegion,
		cfg.GarageBucket,
	)
	if err != nil {
		log.Fatalf("s3 init: %v", err)
	}
	log.Println("✅ garage s3 configured")

	// ── Handler ─────────────────────────────────────────────────────────────────
	h := &handler.Handler{
		DB:     store,
		Kafka:  producer,
		Media:  media,
		Bucket: cfg.GarageBucket,
	}

	// ── Router ──────────────────────────────────────────────────────────────────
	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Logger)
	r.Use(chimw.Recoverer)
	r.Use(chimw.Timeout(30 * time.Second))

	r.Get("/healthz/ready", h.Healthz)
	r.Get("/healthz/live", h.Healthz)

	// Kong strips JWT and injects X-User-ID before forwarding — no auth middleware here
	r.Post("/posts", h.CreatePost)
	r.Get("/posts/{slug}", h.GetPost)
	r.Patch("/posts/{id}", h.UpdatePost)
	r.Delete("/posts/{id}", h.DeletePost)
	r.Put("/posts/{id}/media", h.UploadMedia)

	log.Printf("post-service listening :%s", cfg.Port)
	if err := http.ListenAndServe(":"+cfg.Port, r); err != nil {
		log.Fatalf("server: %v", err)
	}
}
