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
# File-editor integration tests emulate a GNU/Linux SSH target.
RUN apk add --no-cache coreutils
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/proxbottom ./cmd/proxbottom

FROM alpine:3.23
LABEL org.opencontainers.image.source="https://github.com/SweenLab/proxbottom" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.title="ProxBottom"
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 proxbottom \
    && adduser -S -D -H -u 10001 -G proxbottom proxbottom \
    && mkdir -p /app /data \
    && chown -R proxbottom:proxbottom /data
WORKDIR /app
COPY --from=api /out/proxbottom /app/proxbottom
COPY --from=web /src/web/dist/ /app/web/
USER 10001:10001
ENV PROXBOTTOM_ADDR=0.0.0.0:8008 \
    PROXBOTTOM_DATA_DIR=/data \
    PROXBOTTOM_WEB_DIR=/app/web
EXPOSE 8008
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8008/api/health || exit 1
ENTRYPOINT ["/app/proxbottom"]
