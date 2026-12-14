include .env
export

COMPOSE := docker compose --env-file .env -f deploy/compose.yaml
GOOSE   := goose -dir db/migrations postgres "$(DATABASE_URL)"

.PHONY: db-up db-down db-reset migrate-up migrate-down migrate-status migrate-new

db-up:            ## Start the Postgres container
	$(COMPOSE) up -d --wait postgres

db-down:          ## Stop containers (data is kept)
	$(COMPOSE) down

db-reset:         ## Wipe all data and rebuild from scratch (pre-sharing stage only)
	$(COMPOSE) down -v
	$(COMPOSE) up -d --wait postgres
	$(GOOSE) up

migrate-up:       ## Apply all pending migrations
	$(GOOSE) up

migrate-down:     ## Roll back the latest migration
	$(GOOSE) down

migrate-status:   ## Show which migrations are applied
	$(GOOSE) status

migrate-new:      ## Create a migration: make migrate-new name=add_entry_tags
	goose -dir db/migrations -s create $(name) sql