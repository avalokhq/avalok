# syntax=docker/dockerfile:1.7
#
# Avalok server image: ghcr.io/avalokhq/avalok
#
#   docker build -t avalok:dev .
#   docker build -t avalok:dev --build-arg VERSION=2.0.0 --build-arg COMMIT=$(git rev-parse --short HEAD) .
#
# Stages:
#   1. web    builds the React UI (web/ -> web/dist)
#   2. build  compiles a static Go binary with the UI embedded (internal/webui/dist)
#   3. final  distroless static, nonroot (uid 65532), no shell, no package manager
#
# The build stages run on the build machine's own platform ($BUILDPLATFORM) and cross-compile,
# so multi-arch builds (amd64 + arm64) are fast and need no emulation.

# -----------------------------------------------------------------------------
# 1. Frontend
# -----------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM docker.io/library/node:25-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund --loglevel=error
COPY web/ ./
RUN npm run build

# -----------------------------------------------------------------------------
# 2. Go binary
# -----------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
# Replace whatever is in internal/webui/dist with the fresh UI build (keep .gitkeep).
RUN find internal/webui/dist -mindepth 1 ! -name .gitkeep -exec rm -rf {} + 2>/dev/null; mkdir -p internal/webui/dist
COPY --from=web /src/web/dist/ ./internal/webui/dist/
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
      -ldflags "-s -w \
        -X github.com/avalokhq/avalok/internal/version.Version=${VERSION} \
        -X github.com/avalokhq/avalok/internal/version.Commit=${COMMIT} \
        -X github.com/avalokhq/avalok/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/avalok ./cmd/avalok

# -----------------------------------------------------------------------------
# 3. Runtime
# -----------------------------------------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
LABEL org.opencontainers.image.title="Avalok" \
      org.opencontainers.image.description="Kubernetes-native live log tailing for pods, VMs and object storage" \
      org.opencontainers.image.url="https://github.com/avalokhq/avalok" \
      org.opencontainers.image.source="https://github.com/avalokhq/avalok" \
      org.opencontainers.image.documentation="https://github.com/avalokhq/avalok/tree/main/deploy" \
      org.opencontainers.image.vendor="Avalok" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}"

COPY --from=build /out/avalok /avalok
USER 65532:65532

# 8080: UI, REST API, WebSockets and /healthz. Publish this one.
# 9090: internal only (/metrics, /livez, /readyz, hub-to-hub RPC). Never publish it.
EXPOSE 8080 9090

# There is no curl in distroless; the binary checks its own /healthz.
# (Ignored by Kubernetes, which uses the chart's probes, and by OCI-format podman builds.)
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --retries=3 \
  CMD ["/avalok", "healthcheck"]

ENTRYPOINT ["/avalok"]
CMD ["run"]
