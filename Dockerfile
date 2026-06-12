FROM golang:1.25-alpine AS builder

RUN apk add --no-cache gcc musl-dev sqlite-dev

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY *.go ./
RUN CGO_ENABLED=1 GOOS=linux go build -o bot .

# ── Runtime stage ──────────────────────────────────────────────────────────
FROM alpine:3.19

RUN apk add --no-cache sqlite-libs ca-certificates tzdata

WORKDIR /app
COPY --from=builder /app/bot .

# Data directory for the SQLite database
VOLUME ["/app/data"]

ENV TELEGRAM_BOT_TOKEN=""
ENV DB_PATH="/app/data/scheduler.db"

ENTRYPOINT ["./bot"]
