.DEFAULT_GOAL := help

COMPOSE = docker compose
MIGRATE = docker run --rm \
	--network $$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.NetworkID}}{{end}}' $$($(COMPOSE) ps -q postgres)) \
	-v "$(CURDIR)/migrations:/migrations:ro" \
	-e PGUSER="$$($(COMPOSE) exec -T postgres printenv POSTGRES_USER)" \
	-e PGPASSWORD="$$($(COMPOSE) exec -T postgres printenv POSTGRES_PASSWORD)" \
	-e PGDATABASE="$$($(COMPOSE) exec -T postgres printenv POSTGRES_DB)" \
	migrate/migrate:v4.18.3 -path=/migrations -database 'postgres://postgres:5432/?sslmode=disable&connect_timeout=5'

.PHONY: help up down logs ps migrate-up migrate-down migrate-version run worker test vet

help:
	@echo "up / down / logs / ps: local PostgreSQL and Redis (down keeps volumes)"
	@echo "migrate-up / migrate-down (one version) / migrate-version"
	@echo "run / worker / test / vet"

up:
	$(COMPOSE) up -d --wait

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs --tail=100

ps:
	$(COMPOSE) ps

migrate-up:
	@$(MIGRATE) up

migrate-down:
	@$(MIGRATE) down 1

migrate-version:
	@$(MIGRATE) version

run:
	go run . -role=api

worker:
	go run . -role=worker

test:
	go test ./... -count=1

vet:
	go vet ./...
