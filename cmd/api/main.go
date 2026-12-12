// Package main is the single explicit wiring/DI entry point for the API (ADR-0028).
// It constructs the platform adapters (Postgres pool, Redis client, HTTP router,
// Firebase auth, audit log, config) and each module's adapters and service, then
// wires them together. No dependency-injection framework — construction is explicit.
package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/nodorapp/api/internal/platform/config"
	"github.com/nodorapp/api/internal/platform/db"
	"github.com/nodorapp/api/internal/platform/httpserver"
	"github.com/nodorapp/api/internal/platform/redisclient"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("config_load_failed", "error", err)
		os.Exit(1)
	}

	connectCtx, cancelConnect := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelConnect()

	pool, err := db.New(connectCtx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("postgres_connect_failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	redisClient, err := redisclient.New(connectCtx, cfg.RedisURL)
	if err != nil {
		logger.Error("redis_connect_failed", "error", err)
		os.Exit(1)
	}
	defer redisClient.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthzHandler(pool, redisClient))

	srv := httpserver.New(":8080", mux, logger)

	go func() {
		logger.Info("http_server_starting", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("http_server_failed", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()

	logger.Info("http_server_stopping")
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("http_server_shutdown_failed", "error", err)
	}
}

// healthzHandler reports whether the API can reach Postgres and Redis, so
// Phase 1's wiring (db pool + redis client + http server) is actually
// verifiable instead of just assumed.
func healthzHandler(pool *pgxpool.Pool, redisClient *redis.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		status := http.StatusOK
		body := map[string]string{"postgres": "up", "redis": "up"}

		if err := pool.Ping(ctx); err != nil {
			status = http.StatusServiceUnavailable
			body["postgres"] = "down"
		}
		if err := redisClient.Ping(ctx).Err(); err != nil {
			status = http.StatusServiceUnavailable
			body["redis"] = "down"
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
}
