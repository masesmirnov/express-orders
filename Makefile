.PHONY: run build test cover fmt vet race swagger check

run:
	go run ./cmd/api

build:
	go build ./...

test:
	go test ./...

cover:
	go test ./... -coverprofile=coverage.out
	go tool cover -func=coverage.out

fmt:
	gofmt -w .

vet:
	go vet ./...

race:
	go test -race ./...

swagger:
	go run github.com/swaggo/swag/cmd/swag@v1.16.3 init -g cmd/api/main.go -o docs --parseInternal

check: fmt vet test build
