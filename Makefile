DATABASE_URL ?= postgres://orders:orders@localhost:5432/orders?sslmode=disable
TEST_DATABASE_URL ?= postgres://orders:orders@localhost:5432/orders_test?sslmode=disable

export DATABASE_URL
export TEST_DATABASE_URL

.PHONY: run build test test-integration race cover fmt vet lint swagger check up down db-up db-down migrate-up migrate-down migrate-status

run:
	go run ./cmd/api

build:
	go build ./...

test:
	go test ./...

test-integration:
	go test -tags=integration -count=1 ./internal/repository/postgres/...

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

swagger:
	go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g cmd/api/main.go -o docs --parseInternal

check: fmt vet test build

up:
	docker compose up -d --build --wait

down:
	docker compose down

db-up:
	docker compose up -d --wait postgres
	docker compose exec -T postgres psql -U orders -d orders -tc "SELECT 1 FROM pg_database WHERE datname = 'orders_test'" | grep -q 1 || \
		docker compose exec -T postgres psql -U orders -d orders -c "CREATE DATABASE orders_test"

db-down:
	docker compose down

migrate-up:
	go run ./cmd/migrate -up

migrate-down:
	go run ./cmd/migrate -down

migrate-status:
	go run ./cmd/migrate -status
