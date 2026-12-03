POSTGRES ?= postgres://orders:orders@localhost:5432
DATABASE_URL ?= $(POSTGRES)/orders?sslmode=disable
TEST_DATABASE_URL ?= $(POSTGRES)/orders_test?sslmode=disable
TEST_CATALOG_DATABASE_URL ?= $(POSTGRES)/catalog_test?sslmode=disable
TEST_CART_DATABASE_URL ?= $(POSTGRES)/cart_test?sslmode=disable
TEST_KAFKA_BROKERS ?= localhost:9092

export DATABASE_URL
export TEST_DATABASE_URL
export TEST_CATALOG_DATABASE_URL
export TEST_CART_DATABASE_URL
export TEST_KAFKA_BROKERS

INTEGRATION = ./internal/repository/postgres/... ./internal/broker/...

BUF = go run github.com/bufbuild/buf/cmd/buf@v1.75.0
K6 = docker run --rm -i --network express-orders_default --env-file .env -e BASE_URL=http://gateway:8080 -e RATE=$(RATE) -e DURATION=$(DURATION) -e BUYERS=$(BUYERS) -e PRODUCTS=$(PRODUCTS) -e FIRST_PRODUCT=$(FIRST_PRODUCT) -e PRODUCT=$(PRODUCT) -v "$(CURDIR)/loadtest:/scripts:ro" grafana/k6:2.4.0 run

.PHONY: up down db-up run build test test-integration race cover fmt vet lint proto swagger check migrate-up migrate-down migrate-status load-browse load-checkout load-last-items

up:
	docker compose up -d --build --wait

down:
	docker compose down

db-up:
	docker compose up -d --wait postgres kafka

run:
	set -a && . ./.env && set +a && go run ./cmd/api

build:
	go build ./...

test:
	go test ./...

test-integration:
	go test -tags=integration -count=1 $(INTEGRATION)

race:
	go test -race ./...

cover:
	go test ./... -coverprofile=coverage.out
	go tool cover -func=coverage.out

fmt:
	gofmt -w .

vet:
	go vet -tags=integration ./...

lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run --build-tags=integration ./...
	$(BUF) lint

proto:
	$(BUF) generate

swagger:
	go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g cmd/api/main.go -o docs --parseInternal

check: fmt vet test build

migrate-up:
	go run ./cmd/migrate -service orders -up

migrate-down:
	go run ./cmd/migrate -service orders -down

migrate-status:
	go run ./cmd/migrate -service orders -status

load-browse:
	$(K6) /scripts/browse.js

load-checkout:
	$(K6) /scripts/checkout.js

load-last-items:
	$(K6) /scripts/last-items.js
