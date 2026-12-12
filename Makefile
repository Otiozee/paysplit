SHELL := /bin/sh
BINARY := bin/paysplit
GOFLAGS := -trimpath
CGO_ENABLED := 0
ENV_FILE := .env
LOAD_ENV = set -a; [ -f $(ENV_FILE) ] && . ./$(ENV_FILE); set +a;

.PHONY: help run build test cover fmt vet lint clean docker-build docker-up docker-down seed-env

help:
	@echo "paysplit targets:"
	@echo "  make run          start the API (loads .env)"
	@echo "  make build        build bin/paysplit (CGO disabled)"
	@echo "  make test         run the test suite"
	@echo "  make cover        tests with coverage summary"
	@echo "  make fmt vet lint format/vet/check formatting"
	@echo "  make docker-build build the container image"
	@echo "  make docker-up    start via docker compose"
	@echo "  make seed-env     copy .env.example to .env if missing"

seed-env:
	@[ -f .env ] || cp .env.example .env

run:
	@$(LOAD_ENV) CGO_ENABLED=$(CGO_ENABLED) go run $(GOFLAGS) ./cmd/api

build:
	@mkdir -p bin
	CGO_ENABLED=$(CGO_ENABLED) go build $(GOFLAGS) -o $(BINARY) ./cmd/api
	@echo "built $(BINARY)"

test:
	CGO_ENABLED=$(CGO_ENABLED) go test ./... -count=1

cover:
	CGO_ENABLED=$(CGO_ENABLED) go test ./... -count=1 -coverprofile=coverage.out
	@CGO_ENABLED=$(CGO_ENABLED) go tool cover -func=coverage.out | tail -1

fmt:
	gofmt -w ./cmd ./internal

vet:
	CGO_ENABLED=$(CGO_ENABLED) go vet ./...

lint:
	@fmt_out=$$(gofmt -l ./cmd ./internal); \
	if [ -n "$$fmt_out" ]; then echo "gofmt needed:"; echo "$$fmt_out"; exit 1; fi
	CGO_ENABLED=$(CGO_ENABLED) go vet ./...

clean:
	rm -rf bin coverage.out data/*.db data/*.db-shm data/*.db-wal

docker-build:
	docker build -t paysplit-api:local .

docker-up:
	docker compose up --build -d

docker-down:
	docker compose down
