package config

import "os"

// Config holds all runtime configuration for embedding-client.
// Defaults match PLATFORM_CONNECTIONS.md cluster DNS names.
type Config struct {
	Port string

	// Valkey — embed endpoint URL poll + vector cache
	ValkeyAddr     string
	ValkeyPassword string

	// Milvus — vector write destination
	MilvusAddr string

	// Kafka — consume post.published and embed.requested
	KafkaBrokers string
}

func Load() *Config {
	return &Config{
		Port: getEnv("PORT", "8080"),

		ValkeyAddr:     getEnv("VALKEY_ADDR", "valkey.valkey.svc.cluster.local:6379"),
		ValkeyPassword: getEnv("VALKEY_PASSWORD", "Valkey@2025!"),

		MilvusAddr: getEnv("MILVUS_ADDR", "milvus.milvus.svc.cluster.local:19530"),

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
