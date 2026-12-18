# GoPress Build, Release, Transpile, Site Templates, Benchmark & Test Tasks

VERSION    ?= $(shell cat VERSION 2>/dev/null || echo 0.0.0-dev)
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || echo dev)
LDFLAGS    := -s -w -X github.com/gopress/gopress/internal/version.Version=$(VERSION) -X github.com/gopress/gopress/internal/version.Commit=$(COMMIT) -X github.com/gopress/gopress/internal/version.BuildDate=$(BUILD_DATE)

.PHONY: help version version-check bump-patch bump-minor bump-major fetch oracle-up oracle-down transpile admin-build build docker-build run test test-e2e test-parity bench site-list security-check clean

help:
	@echo "GoPress Tasks (current version: v$(VERSION)):"
	@echo "  make version        - Show current GoPress version, commit, tag & sync status"
	@echo "  make bump-patch     - Bump patch version (X.Y.Z -> X.Y.Z+1)"
	@echo "  make bump-minor     - Bump minor version (X.Y.Z -> X.Y+1.0)"
	@echo "  make bump-major     - Bump major version (X.Y.Z -> X+1.0.0)"
	@echo "  make build          - Build React 19 Admin SPA + all GoPress CLIs stamped with v$(VERSION)"
	@echo "  make admin-build    - Build embedded React 19 Admin SPA (web/admin/dist)"
	@echo "  make run            - Run GoPress server (:8080)"
	@echo "  make test           - Run go vet + all Go core, transpiler & bench unit tests"
	@echo "  make test-e2e       - Run Real Estate (229 PHP) & Community (1,047 PHP) E2E migration tests"
	@echo "  make test-parity    - Run live differential parity suite (GoPress :8080 vs PHP WP :8081)"
	@echo "  make bench          - Run GoPress vs PHP WP benchmark + safety audit & update docs"
	@echo "  make site-list      - List full GitHub WordPress site templates (gopress-site)"
	@echo "  make fetch          - Download reference WordPress core, themes & plugins"
	@echo "  make oracle-up      - Start MariaDB + Valkey + Mailpit + PHP 8.4 WordPress Oracle (:8081)"
	@echo "  make oracle-down    - Stop & remove dev Docker containers"
	@echo "  make transpile      - Transpile wp-content themes & plugins into bundles/*.cas"
	@echo "  make docker-build   - Build multi-stage production Docker image (gopress:latest)"
	@echo "  make security-check - Run Go security tests + SliceVM 6-vector OCap/SES verifier"
	@echo "  make clean          - Remove local bin/ build outputs"

fetch:
	powershell -ExecutionPolicy Bypass -File ./scripts/fetch-reference.ps1

oracle-up:
	docker compose -f env/docker-compose.yml up -d db valkey mailpit wp-php
	docker compose -f env/docker-compose.yml --profile seed run --rm wp-seed

oracle-down:
	docker compose -f env/docker-compose.yml down

transpile:
	go run ./cmd/gopress-transpile

admin-build:
	cd web/admin && npm ci && npm run build

version:
	go run ./cmd/gopress-release show

version-check:
	go run ./cmd/gopress-release check

bump-patch:
	go run ./cmd/gopress-release bump patch

bump-minor:
	go run ./cmd/gopress-release bump minor

bump-major:
	go run ./cmd/gopress-release bump major

build: admin-build
	go build -ldflags "$(LDFLAGS)" -o bin/gopress ./cmd/gopress
	go build -ldflags "$(LDFLAGS)" -o bin/gopress-mcp ./cmd/gopress-mcp
	go build -ldflags "$(LDFLAGS)" -o bin/gopress-transpile ./cmd/gopress-transpile
	go build -ldflags "$(LDFLAGS)" -o bin/gopress-migrate ./cmd/gopress-migrate
	go build -ldflags "$(LDFLAGS)" -o bin/gopress-bench ./cmd/gopress-bench
	go build -ldflags "$(LDFLAGS)" -o bin/gopress-site ./cmd/gopress-site

docker-build:
	docker build -t gopress:latest .

run:
	go run ./cmd/gopress

test:
	go vet ./...
	go test -count=1 ./internal/... ./transpiler/... ./cmd/gopress-bench/...

test-e2e:
	go test -v -count=1 ./tests/migration_e2e/...

test-parity:
	go test -v -count=1 ./tests/parity/...

bench:
	go run ./cmd/gopress-bench --update-docs

site-list:
	go run ./cmd/gopress-site list

security-check:
	go test -v -count=1 ./internal/security/... ./internal/phpser/... ./internal/httpapi/...
	npx --yes @slicevm/cli verify-security

clean:
	rm -rf bin/
