# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -ldflags="-s -w" -o /out/paysplit ./cmd/api

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 paysplit \
    && mkdir -p /data && chown paysplit:paysplit /data
WORKDIR /app
COPY --from=build /out/paysplit /app/paysplit
USER paysplit
ENV APP_ENV=production \
    PORT=8080 \
    DATA_DIR=/data \
    DATABASE_PATH=/data/paysplit.db
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/paysplit"]
