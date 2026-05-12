package config

import "os"

// Config holds all runtime configuration for search-service.
// Defaults match PLATFORM_CONNECTIONS.md cluster DNS names.
type Config struct {
	Port string

	// Valkey — embed endpoint URL + embedding vector cache
	ValkeyAddr     string
	ValkeyPassword string

	// Milvus — ANN vector search
	MilvusAddr string

	// OpenSearch — BM25 keyword + filter search
	OpenSearchAddr     string
	OpenSearchUser     string
	OpenSearchPassword string
}

func Load() *Config {
	return &Config{
		Port: getEnv("PORT", "8080"),

		ValkeyAddr:     getEnv("VALKEY_ADDR", "valkey.valkey.svc.cluster.local:6379"),
		ValkeyPassword: getEnv("VALKEY_PASSWORD", "Valkey@2025!"),

		MilvusAddr: getEnv("MILVUS_ADDR", "milvus.milvus.svc.cluster.local:19530"),

		OpenSearchAddr:     getEnv("OPENSEARCH_ADDR", "https://opensearch-cluster-master.opensearch.svc.cluster.local:9200"),
		OpenSearchUser:     getEnv("OPENSEARCH_USER", "admin"),
		OpenSearchPassword: getEnv("OPENSEARCH_PASSWORD", "OpenSearch@2025!"),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
