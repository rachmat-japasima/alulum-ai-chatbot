# syntax=docker/dockerfile:1.7
FROM golang:1.26.12-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/knowledge-worker ./cmd/knowledge-worker \
    && if [ -f ./cmd/whatsapp-worker/main.go ]; then \
         CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/whatsapp-worker ./cmd/whatsapp-worker; \
       else \
         echo "services/api/cmd/whatsapp-worker not present; skipping DLV-07 worker binary"; \
       fi \
    && if [ -f ./cmd/knowledge-embedding-worker/main.go ]; then \
         CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/knowledge-embedding-worker ./cmd/knowledge-embedding-worker; \
       else \
         echo "services/api/cmd/knowledge-embedding-worker not present; skipping Gate 3A embedding worker binary"; \
       fi \
    && if [ -f ./cmd/knowledge-embed/main.go ]; then \
         CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/knowledge-embed ./cmd/knowledge-embed; \
       else \
         echo "services/api/cmd/knowledge-embed not present; skipping Gate 3A backfill CLI binary"; \
       fi \
    && if [ -f ./cmd/dead-letter/main.go ]; then \
         CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/dead-letter ./cmd/dead-letter; \
       else \
         echo "services/api/cmd/dead-letter not present; skipping WS6 dead-letter CLI binary"; \
       fi

FROM alpine:3.22

RUN apk add --no-cache ca-certificates \
    && addgroup -S -g 65532 app \
    && adduser -S -D -H -u 65532 -G app app \
    && mkdir -p /var/lib/alulum/knowledge \
    && chown 65532:65532 /var/lib/alulum/knowledge \
    && chmod 0750 /var/lib/alulum/knowledge
WORKDIR /app
# Copies /app/whatsapp-worker when services/api/cmd/whatsapp-worker exists in
# the build stage (integrated DLV-07 tree); same image, non-root final user.
COPY --from=build /out/ /app/
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/health/live || exit 1
ENTRYPOINT ["/app/api"]
