# syntax=docker/dockerfile:1

# --- Build stage -------------------------------------------------------------
# The editor bundle (web/static/js/editor.bundle.js) is committed, so Node.js
# is intentionally not part of the image build.
#
# Run the compiler on the build host platform and cross-compile for the target
# architecture. Running Go under QEMU emulation (for example linux/arm64 on an
# amd64 runner) can stall for many minutes; native Go cross-compilation is fast
# and produces the same static binary because CGO is disabled.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build

# Version baked into the binary (release workflow passes the git tag).
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

# Cache module downloads separately from the source tree.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Static, stripped binary; templates and static assets are embedded via web/embed.go.
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build \
    -buildvcs=false \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/mobiki \
    ./cmd/mobiki

# --- Runtime stage -----------------------------------------------------------
FROM alpine:3.22

# ca-certificates: outgoing TLS (if ever needed); wget: HEALTHCHECK.
RUN apk add --no-cache ca-certificates wget \
    && addgroup -S -g 10001 mobiki \
    && adduser -S -D -H -u 10001 -G mobiki -s /sbin/nologin mobiki \
    && mkdir -p /app /data \
    && chown -R 10001:10001 /app /data

WORKDIR /app

COPY --from=build --chown=10001:10001 /out/mobiki /app/mobiki

# Runtime data lives only in the volume; no user data is baked into the image.
VOLUME ["/data"]

USER 10001:10001

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/app/mobiki"]
CMD ["-config", "/app/config.json", "-data", "/data"]
