# GoPress Build, Release, Transpile, Site Templates, Benchmark & Test Tasks

VERSION    ?= $(shell cat VERSION 2>/dev/null || echo 0.0.0-dev)
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || echo dev)
LDFLAGS    := -s -w -X github.com/gopress/gopress/internal/version.Version=$(VERSION) -X github.com/gopress/gopress/internal/version.Commit=$(COMMIT) -X github.com/gopress/gopress/internal/version.BuildDate=$(BUILD_DATE)
SITE       ?= commerce

.PHONY: help version version-check bump-patch bump-minor bump-major fetch oracle-up oracle-down transpile admin-build build docker-build run test test-e2e test-parity bench site-list example-list example-up example-oracle example-compare example-down example-clean example-commerce example-community example-realestate down security-check clean

help:
	@echo "GoPress Tasks (current version: v$(VERSION)):"
	@echo "  make example-up SITE=commerce     - Boot example site on GoPress only (commerce|community|realestate)"
	@echo "  make example-oracle SITE=commerce - Boot example on GoPress + PHP 8.4 WP Oracle side-by-side (Docker)"
	@echo "  make example-compare SITE=commerce- Run automated GoPress vs PHP WP parity check"
	@echo "  make example-down                 - Stop & remove ALL example + Docker compose containers"
	@echo "  make example-clean                - Run example-down + wipe .cache/sites"
	@echo "  make example-list                 - List available real-world WordPress example templates"
	@echo "  make version                      - Show current GoPress version, commit, tag & sync status"
	@echo "  make bump-patch|minor|major       - Bump SemVer atomically across VERSION, Go, Admin SPA & CHANGELOG"
	@echo "  make build                        - Build React 19 Admin SPA + all GoPress CLIs stamped with v$(VERSION)"
	@echo "  make run                          - Run GoPress server (:8080)"
	@echo "  make test                         - Run go vet + all Go core, transpiler & bench unit tests"
	@echo "  make test-e2e                     - Run Real Estate & Community E2E migration tests"
	@echo "  make test-parity                  - Run live differential parity suite (GoPress :8080 vs PHP WP :8081)"
	@echo "  make bench                        - Run GoPress vs PHP WP benchmark + safety audit & update docs"
	@echo "  make oracle-up / oracle-down      - Start or stop main showcase Docker stack (MariaDB/Valkey/WP Oracle)"
	@echo "  make transpile                    - Transpile wp-content themes & plugins into bundles/*.cas"
	@echo "  make docker-build                 - Build multi-stage production Docker image (gopress:latest)"
	@echo "  make security-check               - Run Go security tests + SliceVM 6-vector OCap/SES verifier"
	@echo "  make clean                        - Remove local bin/ build outputs"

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

site-list example-list:
	go run ./cmd/gopress-site list

example-up:
	go run ./cmd/gopress-site up $(SITE)

example-commerce:
	go run ./cmd/gopress-site up commerce

example-community:
	go run ./cmd/gopress-site up community

example-realestate:
	go run ./cmd/gopress-site up realestate

example-oracle:
	docker compose -f env/docker-compose.yml up -d --wait db valkey mailpit
	go run ./cmd/gopress-site up $(SITE) --oracle

example-compare:
	go run ./cmd/gopress-site compare $(SITE)

example-down down:
	-go run ./cmd/gopress-site down commerce
	-go run ./cmd/gopress-site down community
	-go run ./cmd/gopress-site down realestate
	-docker compose -f env/docker-compose.yml down
	-docker compose down

example-clean: example-down
	rm -rf .cache/sites

security-check:
	go test -v -count=1 ./internal/security/... ./internal/phpser/... ./internal/httpapi/...
	npx --yes @slicevm/cli verify-security

clean:
	rm -rf bin/
