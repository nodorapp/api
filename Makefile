-include .env
export

MIGRATIONS_DIR := internal/migrations

.PHONY: up down migrate-up migrate-down test run test-login

up:
	docker compose up -d

down:
	docker compose down

migrate-up:
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" up

migrate-down:
	goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" down

test:
	go test ./...

run:
	go run ./cmd/api

# Dev-only: creates/signs in a real Firebase test user (no mobile/web
# client needed) and logs them in against this backend's own
# /auth/login, printing a real access_token to use for manual testing.
test-login:
	go run ./cmd/devtools/testlogin
