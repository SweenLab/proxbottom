# Build the UI once, then serve the compiled files from Go.
FROM node:24-alpine AS web
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
WORKDIR /src/web
RUN npm ci --no-audit --no-fund
COPY web/ ./
COPY assets/branding/ /src/assets/branding/
RUN npm run build

FROM golang:1.26-alpine AS api
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/dockbottom ./cmd/dockbottom

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 dockbottom \
    && adduser -S -D -H -u 10001 -G dockbottom dockbottom \
    && mkdir -p /app /data \
    && chown -R dockbottom:dockbottom /data
WORKDIR /app
COPY --from=api /out/dockbottom /app/dockbottom
COPY --from=web /src/web/dist/ /app/web/
USER 10001:10001
ENV DOCKBOTTOM_ADDR=0.0.0.0:8080 \
    DOCKBOTTOM_DATA_DIR=/data \
    DOCKBOTTOM_WEB_DIR=/app/web
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/api/health || exit 1
ENTRYPOINT ["/app/dockbottom"]
