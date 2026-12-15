// Package platform holds process-level wiring: config, database, logging.
package platform

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

type Config struct {
	Env            string
	LogLevel       string
	DatabaseURL    string
	HTTPAddr       string
	JWTSecret      string
	AccessTTL      time.Duration
	RefreshTTL     time.Duration
	AppleClientID  string
	IdempotencyTTL time.Duration
}

// env trims spaces: `include .env` in the Makefile keeps the padding before inline comments.
func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func LoadConfig() (Config, error) {
	c := Config{
		Env:           env("APP_ENV", "prod"), // fail closed: dev tools need APP_ENV=local
		LogLevel:      env("LOG_LEVEL", "info"),
		DatabaseURL:   env("DATABASE_URL", ""),
		HTTPAddr:      env("API_HTTP_ADDR", ":8080"),
		JWTSecret:     env("JWT_SECRET", ""),
		AppleClientID: env("APPLE_CLIENT_ID", ""),
	}
	for _, d := range []struct {
		key, fallback string
		dst           *time.Duration
	}{
		{"JWT_ACCESS_TTL", "15m", &c.AccessTTL},
		{"JWT_REFRESH_TTL", "720h", &c.RefreshTTL},
		{"IDEMPOTENCY_KEY_TTL", "24h", &c.IdempotencyTTL},
	} {
		v, err := time.ParseDuration(env(d.key, d.fallback))
		if err != nil || v <= 0 {
			return c, fmt.Errorf("%s: invalid duration", d.key)
		}
		*d.dst = v
	}
	switch {
	case c.DatabaseURL == "":
		return c, errors.New("DATABASE_URL is required")
	case len(c.JWTSecret) < 32:
		return c, errors.New("JWT_SECRET must be at least 32 characters")
	case c.Env != "local" && strings.HasPrefix(c.JWTSecret, "change-me"):
		return c, errors.New("JWT_SECRET is still the example value")
	case c.Env != "local" && c.AppleClientID == "":
		return c, errors.New("APPLE_CLIENT_ID is required")
	}
	return c, nil
}
