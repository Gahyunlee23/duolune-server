include .env
export

COMPOSE := docker compose --env-file .env -f deploy/compose.yaml
GOOSE   := goose -dir db/migrations postgres "$(DATABASE_URL)"

.PHONY: db-up db-down db-reset migrate-up migrate-down migrate-status migrate-new \
        seed run-api dev-token generate test test-integration docs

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

seed:             ## Add local test accounts (safe to repeat)
	@test "$(strip $(APP_ENV))" = local || (echo "seed requires APP_ENV=local" && exit 1)
	$(COMPOSE) exec -T postgres psql -v ON_ERROR_STOP=1 -U $(POSTGRES_USER) -d $(POSTGRES_DB) < db/seed/dev.sql

run-api:          ## Run the REST API
	go run ./cmd/api

dev-token:        ## Session for a test user: make dev-token user=stella
	@go run ./cmd/devtoken -user $(user)

generate:         ## Regenerate sqlc code
	cd db && go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate

test:
	go test ./...

# Uses its own database so dev data is left alone.
TEST_DB := duolune_test
TEST_URL := $(subst /$(strip $(POSTGRES_DB))?,/$(TEST_DB)?,$(DATABASE_URL))

test-integration: db-up ## API tests against a fresh throwaway database
	$(COMPOSE) exec -T postgres psql -U $(POSTGRES_USER) -d postgres -c 'DROP DATABASE IF EXISTS $(TEST_DB) WITH (FORCE)' -c 'CREATE DATABASE $(TEST_DB)'
	goose -dir db/migrations postgres "$(TEST_URL)" up
	TEST_DATABASE_URL="$(TEST_URL)" go test -count=1 -tags=integration ./test/integration/

docs:             ## Swagger UI for api/openapi.yaml at http://localhost:8081 (Ctrl+C to stop)
	docker run --rm --name duolune-swagger -p 127.0.0.1:8081:8080 \
		-e SWAGGER_JSON=/spec/openapi.yaml -v "$(CURDIR)/api:/spec:ro" swaggerapi/swagger-ui
