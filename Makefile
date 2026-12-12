-include .env
export

MIGRATIONS_DIR := internal/migrations

.PHONY: up down migrate-up migrate-down test run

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
