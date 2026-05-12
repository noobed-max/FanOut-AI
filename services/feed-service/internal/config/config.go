package config

import "os"

// Config holds all runtime configuration loaded from environment variables.
// Defaults match PLATFORM_CONNECTIONS.md for in-cluster deployment.
type Config struct {
	Port string

	// Valkey (Redis-compatible) — personal feeds, celeb timelines, post metadata
	ValkeyAddr     string
	ValkeyPassword string

	// PostgreSQL read replica — cache miss fallback + cold-start reconstruction
	DatabaseROURL string

	// Kafka bootstrap addresses (comma-separated)
	KafkaBrokers string
}

func Load() *Config {
	return &Config{
		Port: getEnv("PORT", "8080"),

		ValkeyAddr:     getEnv("VALKEY_ADDR", "valkey.valkey.svc.cluster.local:6379"),
		ValkeyPassword: getEnv("VALKEY_PASSWORD", "Valkey@2025!"),

		DatabaseROURL: getEnv("DATABASE_RO_URL",
			"postgres://platform_user:Platform@2025!@postgres-ha-ro.platform.svc.cluster.local:5432/platform"),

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
