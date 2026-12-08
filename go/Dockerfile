# Build context is the repository root (see deploy/lightsail/docker-compose.yml).
FROM golang:1.26-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS builder
ARG GIT_SHA=dev
WORKDIR /src
COPY go/go.mod go/go.sum ./
RUN go mod download
COPY go/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${GIT_SHA}" -o /out/ubyhost-web ./cmd/ubyhost-web

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
RUN apk add --no-cache tesseract-ocr tesseract-ocr-data-eng \
    && adduser -D -u 10001 ubyhost
COPY --from=builder /out/ubyhost-web /usr/local/bin/ubyhost-web
COPY migrations_pg/ /app/migrations_pg/
COPY static/ /app/static/
ENV UBYHOST_GO_ADDR=0.0.0.0:8081 UBYHOST_MIGRATIONS_DIR=/app/migrations_pg UBYHOST_APP_ROOT=/app
USER ubyhost
EXPOSE 8081
ENTRYPOINT ["/usr/local/bin/ubyhost-web"]
