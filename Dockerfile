# ==========================================
# Stage 1: Build Application Binary (Pinned by immutable sha256 digest)
# ==========================================
FROM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS builder

WORKDIR /build

# Build arguments
ARG VERSION=1.0.0

# Install build dependencies
RUN apk add --no-cache git

# Cache Go module dependencies
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Compile optimized static binaries with injected version
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /build/bin/server ./cmd/api && \
    CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /build/bin/create-admin ./cmd/tools/create-admin

# ==========================================
# Stage 2: Minimal Production Runtime (Pinned by immutable sha256 digest)
# ==========================================
FROM alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab

WORKDIR /app

# Install security updates, certificates, and timezone data
RUN apk --no-cache upgrade && apk --no-cache add ca-certificates tzdata

# Create secure non-root user and group
RUN addgroup -S appgroup && adduser -S appuser -G appgroup

# Copy compiled binaries from builder
COPY --from=builder --chown=appuser:appgroup /build/bin/server /app/server
COPY --from=builder --chown=appuser:appgroup /build/bin/create-admin /app/create-admin

# Run as non-root user
USER appuser:appgroup

# Expose HTTP port
EXPOSE 8080

# Container liveness health check
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -qO- http://localhost:8080/healthz || exit 1

ENTRYPOINT ["/app/server"]
