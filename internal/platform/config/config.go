package config

import (
	"fmt"
	"os"
)

// Config holds the API's runtime configuration, loaded from environment
// variables (see .env.example at the repo root).
type Config struct {
	DatabaseURL string
	RedisURL    string

	FirebaseProjectID string

	StripeSecretKey     string
	StripeWebhookSecret string

	SpacesKey    string
	SpacesSecret string
	SpacesBucket string
	SpacesRegion string
}

// Load reads the configuration from the process environment. DatabaseURL and
// RedisURL are required because internal/platform/db and
// internal/platform/redisclient need them to connect; the rest are left
// optional until the modules that use them (auth, billing, observations) are
// built in later phases.
func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:         os.Getenv("DATABASE_URL"),
		RedisURL:            os.Getenv("REDIS_URL"),
		FirebaseProjectID:   os.Getenv("FIREBASE_PROJECT_ID"),
		StripeSecretKey:     os.Getenv("STRIPE_SECRET_KEY"),
		StripeWebhookSecret: os.Getenv("STRIPE_WEBHOOK_SECRET"),
		SpacesKey:           os.Getenv("SPACES_KEY"),
		SpacesSecret:        os.Getenv("SPACES_SECRET"),
		SpacesBucket:        os.Getenv("SPACES_BUCKET"),
		SpacesRegion:        os.Getenv("SPACES_REGION"),
	}

	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if cfg.RedisURL == "" {
		return Config{}, fmt.Errorf("REDIS_URL is required")
	}

	return cfg, nil
}
