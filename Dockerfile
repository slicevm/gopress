# Stage 1: Build React 19 Admin SPA
FROM node:22-alpine AS admin-ui
WORKDIR /src/web/admin
COPY web/admin/package*.json ./
RUN npm ci
COPY web/admin/ ./
RUN npm run build

# Stage 2: Build GoPress binaries (gopress, gopress-transpile, gopress-migrate)
FROM golang:1.27-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=admin-ui /src/web/admin/dist ./web/admin/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/gopress ./cmd/gopress \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/gopress-transpile ./cmd/gopress-transpile \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/gopress-migrate ./cmd/gopress-migrate

# Stage 3: Minimal hardened non-root runtime image
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 10001 gopress
WORKDIR /app
COPY --from=go-builder /out/gopress /usr/local/bin/gopress
COPY --from=go-builder /out/gopress-transpile /usr/local/bin/gopress-transpile
COPY --from=go-builder /out/gopress-migrate /usr/local/bin/gopress-migrate
USER 10001:10001
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --start-period=20s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/gopress"]
