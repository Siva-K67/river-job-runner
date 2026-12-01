.PHONY: tidy run build vet test check sqlc sqlc-check migrate-up migrate-down migrate-status migrate-new tools

GOBIN := $(shell go env GOPATH)/bin
GOOSE := $(GOBIN)/goose
SQLC := $(GOBIN)/sqlc

# Same version as the goose library in go.mod, which the tests use.
GOOSE_VERSION ?= v3.29.0
SQLC_VERSION ?= latest

$(GOOSE):
	go install github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION)

$(SQLC):
	go install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)

tools: $(GOOSE) $(SQLC)

tidy:
	go mod tidy

run:
	go run .

build:
	go build ./...

vet:
	go vet ./...

test:
	go test ./...

# Run before every commit.
check: build vet sqlc-check test

sqlc: $(SQLC)
	"$(SQLC)" generate

# Fails if internal/db/sqlc is out of date with the .sql files; run `make sqlc`.
sqlc-check: $(SQLC)
	"$(SQLC)" diff

# Load .env, then run goose against DATABASE_URL.
migrate-up: $(GOOSE)
	set -a && . ./.env && set +a && \
	"$(GOOSE)" -dir db/migrations postgres "$$DATABASE_URL" up

# Rolls back the latest migration only.
migrate-down: $(GOOSE)
	set -a && . ./.env && set +a && \
	"$(GOOSE)" -dir db/migrations postgres "$$DATABASE_URL" down

migrate-status: $(GOOSE)
	set -a && . ./.env && set +a && \
	"$(GOOSE)" -dir db/migrations postgres "$$DATABASE_URL" status

# Creates the next numbered migration, e.g. make migrate-new name=add_foo.
migrate-new: $(GOOSE)
	"$(GOOSE)" -dir db/migrations -s create $(name) sql
