# Multi-stage build for Motion
FROM golang:1.26-bookworm AS builder

WORKDIR /app

# Copy go mod and sum first for caching
COPY go.mod go.sum ./
RUN go mod download

# Copy source
COPY . .

# Build for the target platform (including multi-arch buildx builds). Hardcoding
# GOARCH=amd64 produced an amd64 binary inside arm64 images.
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-$(go env GOARCH)} go build -ldflags="-s -w" -o motion .

# Runtime stage
FROM debian:bookworm-slim

ENV DEBIAN_FRONTEND=noninteractive

RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates ffmpeg fonts-dejavu-core sqlite3 wget && \
    rm -rf /var/lib/apt/lists/*

# Create non-root user
RUN groupadd -r motion && useradd -r -g motion -m -d /app motion

WORKDIR /app

# Copy binary and static files
COPY --from=builder /app/motion /app/motion
COPY --from=builder /app/web /app/web

# Create data directories
RUN mkdir -p /app/data /app/uploads /app/outputs && \
    chown -R motion:motion /app

USER motion

EXPOSE 8080

ENV PORT=8080
ENV APP_ENV=production
ENV SECURE_COOKIES=true

HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD wget --no-verbose --tries=1 --spider http://localhost:8080/health || exit 1

ENTRYPOINT ["/app/motion"]
