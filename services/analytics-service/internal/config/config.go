package config

import "os"

// Config holds all runtime configuration for analytics-service.
// Defaults match PLATFORM_CONNECTIONS.md cluster DNS names.
type Config struct {
	Port string

	// PostgreSQL (pgBouncer pooler for writes, direct RO for reads)
	DatabaseURL   string // pgBouncer write pooler — used for mat. view refresh & increments
	DatabaseROURL string // read-only replica — used for mat. view SELECT queries

	// Valkey — real-time counters + HyperLogLog
	ValkeyAddr     string
	ValkeyPassword string

	// Kafka — consumer for post.viewed and post.published
	KafkaBrokers string
}

func Load() *Config {
	return &Config{
		Port: getEnv("PORT", "8080"),

		DatabaseURL: getEnv("DATABASE_URL",
			"postgres://platform_user:Platform@2025!@postgres-ha-pooler.platform.svc.cluster.local:5432/platform"),
		DatabaseROURL: getEnv("DATABASE_RO_URL",
			"postgres://platform_user:Platform@2025!@postgres-ha-ro.platform.svc.cluster.local:5432/platform"),

		ValkeyAddr:     getEnv("VALKEY_ADDR", "valkey.valkey.svc.cluster.local:6379"),
		ValkeyPassword: getEnv("VALKEY_PASSWORD", "Valkey@2025!"),

		KafkaBrokers: getEnv("KAFKA_BROKERS",
			"platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092"),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
