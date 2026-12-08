# syntax=docker/dockerfile:1

# Stage 1: Build the React 19 Slack+Asana+2026 WordPress Admin SPA
FROM node:22-slim AS admin-builder
WORKDIR /src/web/admin
COPY web/admin/package.json web/admin/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/admin/ ./
RUN npm run build

# Stage 2: Build GoPress Core & Transpiler binaries with embedded Admin SPA
FROM golang:1.26-bookworm AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
COPY --from=admin-builder /src/web/admin/dist ./web/admin/dist
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/gopress ./cmd/gopress \
 && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/gopress-transpile ./cmd/gopress-transpile

# Stage 3: Minimal Production Runtime (GoPress + SliceVM CLI, non-root user)
FROM node:22-slim AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl \
 && rm -rf /var/lib/apt/lists/* \
 && npm install -g @slicevm/cli@0.15.5 \
 && useradd --create-home --shell /bin/bash gopress

WORKDIR /app
COPY --from=go-builder /out/gopress /usr/local/bin/gopress
COPY --from=go-builder /out/gopress-transpile /usr/local/bin/gopress-transpile
COPY runtime/ ./runtime/
COPY themes/ ./themes/

RUN mkdir -p /app/bundles /app/reference/wordpress/wp-content/uploads \
 && chown -R gopress:gopress /app

USER gopress
EXPOSE 8080
ENV GOPRESS_ADDR=:8080 \
    GOPRESS_BUNDLE_DIR=/app/bundles

HEALTHCHECK --interval=15s --timeout=3s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8080/wp-json/ || exit 1

ENTRYPOINT ["/usr/local/bin/gopress"]
