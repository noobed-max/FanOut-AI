package config

import (
	"os"
	"time"
)

// Config holds all runtime configuration loaded from env vars.
// Defaults match PLATFORM_CONNECTIONS.md values so the service
// starts without extra setup in dev.
type Config struct {
	// Server
	Port string

	// PostgreSQL (write via pgBouncer)
	DatabaseURL string

	// Valkey / Redis-compatible
	ValkeyAddr     string
	ValkeyPassword string

	// JWT
	JWTAccessTTL  time.Duration
	JWTRefreshTTL time.Duration

	// Dev mode — when true, auto-generate RSA keypair instead of using OpenBao
	DevMode bool

	// OpenBao (only used when DevMode=false)
	OpenBaoAddr string
	OpenBaoRole string
}

func Load() *Config {
	return &Config{
		Port: getEnv("PORT", "8080"),

		DatabaseURL: getEnv("DATABASE_URL",
			"postgres://platform_user:Platform@2025!@postgres-ha-pooler.platform.svc.cluster.local:5432/platform"),

		ValkeyAddr:     getEnv("VALKEY_ADDR", "valkey.valkey.svc.cluster.local:6379"),
		ValkeyPassword: getEnv("VALKEY_PASSWORD", "Valkey@2025!"),

		JWTAccessTTL:  15 * time.Minute,
		JWTRefreshTTL: 30 * 24 * time.Hour,

		DevMode: getEnv("DEV_MODE", "true") == "true",

		OpenBaoAddr: getEnv("OPENBAO_ADDR", "http://openbao.openbao.svc.cluster.local:8200"),
		OpenBaoRole: getEnv("OPENBAO_ROLE", "auth-service"),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
