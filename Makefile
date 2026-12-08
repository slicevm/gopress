# GoPress Build, Transpile, Test & Showcase Tasks

.PHONY: help fetch oracle-up oracle-down transpile admin-build build docker-build run test test-parity security-check clean

help:
	@echo "GoPress Tasks:"
	@echo "  make fetch          - Download latest WordPress + Twenty Twenty-One + CF7 + ACF Free"
	@echo "  make oracle-up      - Start MariaDB + Mailpit + Official PHP WordPress Oracle (:8081) & seed DB"
	@echo "  make transpile      - Transpile Twenty Twenty-One + 4 real plugins into bundles/site.cas"
	@echo "  make admin-build    - Build React 19 Slack+Asana+WP2026 Admin SPA (web/admin/dist)"
	@echo "  make build          - Build Admin SPA + bin/gopress and bin/gopress-transpile"
	@echo "  make docker-build   - Build multi-stage production Docker image (gopress:latest)"
	@echo "  make run            - Run GoPress server (:8080) with Showcase UI at /_gopress/"
	@echo "  make test           - Run all Go unit, security, transpiler & SliceVM integration tests"
	@echo "  make test-parity    - Run live differential parity suite (GoPress :8080 vs PHP WP :8081)"
	@echo "  make security-check - Run SliceVM 6-vector OCap/SES/Fuel security verifier + Go security tests"

fetch:
	powershell -ExecutionPolicy Bypass -File ./scripts/fetch-reference.ps1

oracle-up:
	docker compose -f env/docker-compose.yml up -d db mailpit wp-php
	docker compose -f env/docker-compose.yml --profile seed run --rm wp-seed

oracle-down:
	docker compose -f env/docker-compose.yml down

transpile:
	go run ./cmd/gopress-transpile

admin-build:
	cd web/admin && npm ci && npm run build

build: admin-build
	go build -o bin/gopress.exe ./cmd/gopress
	go build -o bin/gopress-transpile.exe ./cmd/gopress-transpile

docker-build:
	docker build -t gopress:latest .

run:
	go run ./cmd/gopress

test:
	go vet ./...
	go test -v ./internal/... ./transpiler/...

test-parity:
	go test -v ./tests/parity/...

security-check:
	go test -v ./internal/security/... ./internal/phpser/... ./internal/httpapi/...
	npx --yes @slicevm/cli verify-security
