package config

import (
	"fmt"
	"os"
	"strings"
)

// Config holds the API's runtime configuration, loaded from environment
// variables (see .env.example at the repo root).
type Config struct {
	DatabaseURL string
	RedisURL    string

	FirebaseProjectID string
	AuthJWTSecret     string

	StripeSecretKey     string
	StripeWebhookSecret string
	APIBaseURL          string

	// WebBaseURL is apps/console's own public base URL, used to build
	// the invite-accept link an invitation email sends (e.g.
	// https://console.nodora.app/invite?token=...). No ADR sets this;
	// a local-dev default is harmless, the same reasoning as APIBaseURL.
	WebBaseURL string

	// ResendAPIKey/ResendFromAddress configure transactional email
	// (ADR-0012). Both optional: an empty ResendAPIKey leaves
	// internal/platform/email.Client logging instead of sending, so
	// welcome/invite/purchase-receipt email stays off until a real key
	// is set, the same "off until configured" shape as SentryDSN below.
	ResendAPIKey      string
	ResendFromAddress string

	SpacesKey    string
	SpacesSecret string
	SpacesBucket string
	SpacesRegion string

	// CORSAllowedOrigins lists the browser origins apps/console may be
	// served from (e.g. http://localhost:5173 in dev, the real console
	// domain in production) — mobile's native HTTP client never needs
	// this, since CORS is a browser-only mechanism (ADR-0038).
	CORSAllowedOrigins []string

	// SentryDSN is optional: an empty value leaves the Sentry SDK uninitialized
	// (sentry.Init no-ops), so Sentry stays off until this is set.
	SentryDSN string
	// SentryEnvironment tags events with their environment and picks the
	// tracing sample rate (main.go samples lower outside "production").
	// Defaults to "development" when unset.
	SentryEnvironment string
}

// Load reads the configuration from the process environment. DatabaseURL,
// RedisURL, FirebaseProjectID, and AuthJWTSecret are required because
// internal/platform/db, internal/platform/redisclient, and
// internal/platform/auth all need them to function (ADR-0029). The Spaces
// credentials are required too: every client (web and mobile) uploads and
// downloads observation/document files by PUTting/GETting a URL this
// backend presigns (internal/platform/storage, ADR-0008), so a missing key
// here would only surface later as a runtime failure on the first real
// upload — failing at startup instead. Stripe/APIBaseURL/Sentry/Resend are
// left optional: billing, error reporting, and transactional email can
// each run with their own off.
func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:         os.Getenv("DATABASE_URL"),
		RedisURL:            os.Getenv("REDIS_URL"),
		FirebaseProjectID:   os.Getenv("FIREBASE_PROJECT_ID"),
		AuthJWTSecret:       os.Getenv("AUTH_JWT_SECRET"),
		StripeSecretKey:     os.Getenv("STRIPE_SECRET_KEY"),
		StripeWebhookSecret: os.Getenv("STRIPE_WEBHOOK_SECRET"),
		APIBaseURL:          os.Getenv("API_BASE_URL"),
		WebBaseURL:          os.Getenv("WEB_BASE_URL"),
		ResendAPIKey:        os.Getenv("RESEND_API_KEY"),
		ResendFromAddress:   os.Getenv("RESEND_FROM_ADDRESS"),
		SpacesKey:           os.Getenv("SPACES_KEY"),
		SpacesSecret:        os.Getenv("SPACES_SECRET"),
		SpacesBucket:        os.Getenv("SPACES_BUCKET"),
		SpacesRegion:        os.Getenv("SPACES_REGION"),
		SentryDSN:           os.Getenv("SENTRY_DSN"),
		SentryEnvironment:   os.Getenv("SENTRY_ENVIRONMENT"),
		CORSAllowedOrigins:  splitAndTrim(os.Getenv("CORS_ALLOWED_ORIGINS")),
	}

	if cfg.SentryEnvironment == "" {
		cfg.SentryEnvironment = "development"
	}

	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if cfg.RedisURL == "" {
		return Config{}, fmt.Errorf("REDIS_URL is required")
	}
	if cfg.FirebaseProjectID == "" {
		return Config{}, fmt.Errorf("FIREBASE_PROJECT_ID is required")
	}
	if cfg.AuthJWTSecret == "" {
		return Config{}, fmt.Errorf("AUTH_JWT_SECRET is required")
	}
	if cfg.SpacesKey == "" {
		return Config{}, fmt.Errorf("SPACES_KEY is required")
	}
	if cfg.SpacesSecret == "" {
		return Config{}, fmt.Errorf("SPACES_SECRET is required")
	}
	if cfg.SpacesBucket == "" {
		return Config{}, fmt.Errorf("SPACES_BUCKET is required")
	}
	if cfg.SpacesRegion == "" {
		return Config{}, fmt.Errorf("SPACES_REGION is required")
	}
	if cfg.ResendAPIKey != "" && cfg.ResendFromAddress == "" {
		return Config{}, fmt.Errorf("RESEND_FROM_ADDRESS is required when RESEND_API_KEY is set")
	}

	return cfg, nil
}

func splitAndTrim(commaSeparated string) []string {
	if commaSeparated == "" {
		return nil
	}

	parts := strings.Split(commaSeparated, ",")
	origins := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}
	return origins
}
