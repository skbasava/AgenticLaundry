# ── Build stage ────────────────────────────────────────────────────────────────
FROM golang:1.22-alpine AS builder

RUN apk add --no-cache git ca-certificates tzdata

WORKDIR /src

# Copy go workspace and module files
COPY go.work go.work.sum* ./
COPY shared/go.mod shared/go.sum* ./shared/
COPY orchestrator/go.mod orchestrator/go.sum* ./orchestrator/

# Download dependencies (cached layer)
WORKDIR /src/orchestrator
RUN go mod download

# Copy source
WORKDIR /src
COPY shared/ ./shared/
COPY orchestrator/ ./orchestrator/

# Build binary
WORKDIR /src/orchestrator
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w" \
    -o /bin/orchestrator \
    ./cmd/server

# ── Runtime stage ──────────────────────────────────────────────────────────────
FROM alpine:3.19

RUN apk add --no-cache ca-certificates tzdata wget
RUN addgroup -S laundry && adduser -S laundry -G laundry

COPY --from=builder /bin/orchestrator /bin/orchestrator
RUN mkdir -p /secrets && chown laundry:laundry /secrets

USER laundry
EXPOSE 8080

ENTRYPOINT ["/bin/orchestrator"]
