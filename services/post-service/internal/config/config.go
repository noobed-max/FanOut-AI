package config

import "os"

// Config holds all runtime configuration loaded from env vars.
// Defaults match PLATFORM_CONNECTIONS.md for in-cluster dev.
type Config struct {
	Port string

	// PostgreSQL via pgBouncer pooler
	DatabaseURL string

	// Kafka bootstrap addresses (comma-separated)
	KafkaBrokers string

	// Garage S3 (S3-compatible object store)
	GarageEndpoint  string
	GarageAccessKey string
	GarageSecretKey string
	GarageRegion    string
	GarageBucket    string
}

func Load() *Config {
	return &Config{
		Port: getEnv("PORT", "8080"),

		DatabaseURL: getEnv("DATABASE_URL",
			"postgres://platform_user:Platform@2025!@postgres-ha-pooler.platform.svc.cluster.local:5432/platform"),

		KafkaBrokers: getEnv("KAFKA_BROKERS",
			"platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092"),

		GarageEndpoint:  getEnv("GARAGE_ENDPOINT", "http://10.128.0.14:3900"),
		GarageAccessKey: getEnv("GARAGE_ACCESS_KEY", "GK694be3bd237ccb767d361337"),
		GarageSecretKey: getEnv("GARAGE_SECRET_KEY", "a24930f4d96bb026413620b924987bae662954f1cef320edbc5c148b024b30fd"),
		GarageRegion:    getEnv("GARAGE_REGION", "garage"),
		GarageBucket:    getEnv("GARAGE_BUCKET", "media-uploads"),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
