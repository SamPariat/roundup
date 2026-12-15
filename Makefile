VENUE_DIR := services/venue-service
VENUE_MIGRATIONS_DIR := $(VENUE_DIR)/db/migrations
AUTH_DIR := services/auth-service
AUTH_MIGRATIONS_DIR := $(AUTH_DIR)/db/migrations
GATEWAY_DIR := services/gateway
USER_DIR := services/user-service
USER_MIGRATIONS_DIR := $(USER_DIR)/db/migrations
EVENT_DIR := services/event-service
EVENT_MIGRATIONS_DIR := $(EVENT_DIR)/db/migrations
SERVICE_DIRS := $(AUTH_DIR) $(EVENT_DIR) $(GATEWAY_DIR) $(USER_DIR) $(VENUE_DIR)

# Selects services/<name>/.env.<APP_ENV>. Override per command:
#   make user-run APP_ENV=prod
APP_ENV ?= beta
export APP_ENV

# Load test knobs: make load-test VUS=20 DURATION=10m
VUS ?= 10
DURATION ?= 5m

.PHONY: install \
	setup \
	services-up \
	services-down \
	load-test \
	services-logs \
	jwt-keys \
	auth-migrate-up \
	auth-migrate-down \
	auth-migrate-status \
	auth-sqlc \
	auth-run \
	auth-test \
	venue-migrate-up \
	venue-migrate-down \
	venue-migrate-status \
	venue-sqlc \
	venue-run \
	venue-test \
	gateway-run \
	gateway-test \
	user-migrate-up \
	user-migrate-down \
	user-migrate-status \
	user-sqlc \
	user-run \
	user-test \
	event-migrate-up \
	event-migrate-down \
	event-migrate-status \
	event-sqlc \
	event-run \
	event-test

install:
	go install github.com/pressly/goose/v3/cmd/goose@latest
	go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest

# Creates each service's .env.beta from its template. Existing files are kept.
# .env.prod is never generated: copy .env.prod.example by hand and fill in real values.
setup:
	@for dir in $(SERVICE_DIRS); do \
		if [ -f $$dir/.env.beta ]; then \
			echo "keep    $$dir/.env.beta"; \
		else \
			cp $$dir/.env.beta.example $$dir/.env.beta && echo "created $$dir/.env.beta"; \
		fi; \
	done

# Builds and runs all five Go services in Docker alongside the databases
# (compose "services" profile, services/*/.env.$(APP_ENV)), with Grafana
# (http://localhost:3000), Prometheus (http://localhost:9090) and Loki (searched
# through Grafana) from the "observability" profile. Logs: Docker Desktop or
# `make services-logs`. Stop with `make services-down` before `make *-run`,
# since both use the same ports; it leaves the databases running.
services-up:
	docker compose --profile services --profile observability up -d --build

services-down:
	docker compose --profile services --profile observability stop gateway auth-service event-service venue-service user-service prometheus grafana loki alloy

# Sends steady traffic through the gateway as a test user (k6 in Docker, beta dev
# OTP from auth-service's .env.beta) so the Grafana dashboards fill up. Needs
# `make services-up`; beta only; makes no Google Places calls. Compose has no
# top-level name, so its network is <directory>_default.
load-test:
	@if [ "$(APP_ENV)" != "beta" ]; then echo "load-test runs only with APP_ENV=beta (got $(APP_ENV))"; exit 1; fi
	@code=$$(sed -n 's/^OTP_DEV_CODE=//p' $(AUTH_DIR)/.env.beta 2>/dev/null | tail -n 1 | tr -d "\"'"); \
	if [ -z "$$code" ]; then echo "OTP_DEV_CODE is empty or missing in $(AUTH_DIR)/.env.beta"; exit 1; fi; \
	docker run --rm --network $(notdir $(CURDIR))_default -v "$(CURDIR)/loadtest:/scripts:ro" -e OTP_CODE="$$code" -e VUS=$(VUS) -e DURATION=$(DURATION) grafana/k6:2.4.0 run /scripts/traffic.js

services-logs:
	docker compose --profile services logs -f gateway auth-service event-service venue-service user-service

# Generates an Ed25519 keypair for access tokens: the private key goes to
# auth-service (signs), the public key to the gateway (verifies). Run after
# `make setup`. Keeps an existing key; delete JWT_PRIVATE_KEY to regenerate both.
jwt-keys:
	@if grep -q '^JWT_PRIVATE_KEY=".\{1,\}"' $(AUTH_DIR)/.env.beta 2>/dev/null; then \
		echo "keep    JWT keys (delete JWT_PRIVATE_KEY in $(AUTH_DIR)/.env.beta to regenerate)"; \
	else \
		key=$$(openssl genpkey -algorithm ed25519) && \
		pub=$$(printf '%s\n' "$$key" | openssl pkey -pubout) && \
		{ grep -v '^JWT_PRIVATE_KEY=' $(AUTH_DIR)/.env.beta 2>/dev/null; printf 'JWT_PRIVATE_KEY="%s"\n' "$$(printf '%s' "$$key" | awk 'BEGIN{ORS="\\n"} {print}')"; } > $(AUTH_DIR)/.env.beta.tmp && \
		mv $(AUTH_DIR)/.env.beta.tmp $(AUTH_DIR)/.env.beta && \
		{ grep -v '^JWT_PUBLIC_KEY=' $(GATEWAY_DIR)/.env.beta 2>/dev/null; printf 'JWT_PUBLIC_KEY="%s"\n' "$$(printf '%s' "$$pub" | awk 'BEGIN{ORS="\\n"} {print}')"; } > $(GATEWAY_DIR)/.env.beta.tmp && \
		mv $(GATEWAY_DIR)/.env.beta.tmp $(GATEWAY_DIR)/.env.beta && \
		echo "created JWT keypair: private → $(AUTH_DIR)/.env.beta, public → $(GATEWAY_DIR)/.env.beta"; \
	fi

auth-migrate-up:
	goose -dir $(AUTH_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" up

auth-migrate-down:
	goose -dir $(AUTH_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" down

auth-migrate-status:
	goose -dir $(AUTH_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" status

auth-sqlc:
	cd $(AUTH_DIR) && sqlc generate

auth-run:
	cd $(AUTH_DIR) && go run ./cmd

auth-test:
	cd $(AUTH_DIR) && go test ./...

venue-migrate-up:
	goose -dir $(VENUE_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" up

venue-migrate-down:
	goose -dir $(VENUE_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" down

venue-migrate-status:
	goose -dir $(VENUE_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" status

venue-sqlc:
	cd $(VENUE_DIR) && sqlc generate

venue-run:
	cd $(VENUE_DIR) && go run cmd/main.go

venue-test:
	cd $(VENUE_DIR) && go test ./...

gateway-run:
	cd $(GATEWAY_DIR) && go run ./cmd

gateway-test:
	cd $(GATEWAY_DIR) && go test ./...

user-migrate-up:
	goose -dir $(USER_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" up

user-migrate-down:
	goose -dir $(USER_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" down

user-migrate-status:
	goose -dir $(USER_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" status

user-sqlc:
	cd $(USER_DIR) && sqlc generate

user-run:
	cd $(USER_DIR) && go run ./cmd

user-test:
	cd $(USER_DIR) && go test ./...

event-migrate-up:
	goose -dir $(EVENT_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" up

event-migrate-down:
	goose -dir $(EVENT_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" down

event-migrate-status:
	goose -dir $(EVENT_MIGRATIONS_DIR) postgres "$(POSTGRES_DSN)" status

event-sqlc:
	cd $(EVENT_DIR) && sqlc generate

event-run:
	cd $(EVENT_DIR) && go run ./cmd

event-test:
	cd $(EVENT_DIR) && go test ./...
