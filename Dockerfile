# syntax=docker/dockerfile:1

ARG PG_CLIENT_BASE=alpine:3.22

FROM --platform=$BUILDPLATFORM node:24 AS web-build
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN corepack enable && corepack prepare pnpm@11.5.1 --activate \
    && pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.27.5 AS go-build
WORKDIR /src
ARG GOPROXY=https://proxy.golang.org|https://goproxy.cn|direct
ENV GOPROXY=${GOPROXY}
COPY go.mod go.sum ./
RUN --mount=type=cache,id=notifyrelay-go-mod,target=/go/pkg/mod \
    go mod download
COPY . .
COPY --from=web-build /src/web/dist ./web/dist
ARG UPDATE_PUBLIC_KEYS
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
RUN --mount=type=cache,id=notifyrelay-go-mod,target=/go/pkg/mod \
    --mount=type=cache,id=notifyrelay-go-build-${TARGETOS}-${TARGETARCH},target=/root/.cache/go-build \
    make build-server SERVER_OUTPUT=/out/notifyd \
    && cd /out && sha256sum notifyd > notifyd.sha256
# CGO 会静态链接构建环境的 C 运行库，仅检查 GOAMD64 无法发现更高的指令集要求。
RUN set -eu; \
    info="$(/out/notifyd version)"; \
    test "$(printf '%s\n' "$info" | head -n 1)" = "notifyd $VERSION"; \
    printf '%s\n' "$info" | grep -Fx "commit: $COMMIT"; \
    printf '%s\n' "$info" | grep -Fx 'SQLite driver: cgo'; \
    if [ "$TARGETARCH" = amd64 ]; then \
        LC_ALL=C readelf -n /out/notifyd | grep -E 'x86 ISA needed: x86-64-baseline$' || \
            { echo 'Expected x86-64-baseline for linux/amd64' >&2; exit 1; }; \
    fi
RUN mkdir -p /out/data /out/socket

FROM scratch AS release-binary
COPY --from=go-build /out/notifyd /notifyd

# 可选的 PostgreSQL 客户端镜像。运行与发布包相同的静态二进制，主版本必须与服务端匹配。
FROM ${PG_CLIENT_BASE} AS postgres
ARG PG_MAJOR=16
RUN apk add --no-cache ca-certificates postgresql${PG_MAJOR}-client \
    && pg_dump --version && pg_restore --version
WORKDIR /app
COPY --from=go-build /out/notifyd /out/notifyd.sha256 /app/
COPY --from=go-build --chown=65532:65532 /out/data /data
COPY --from=go-build --chown=65532:65532 /out/socket /run/notifyrelay
VOLUME ["/data"]
EXPOSE 8080 26549/tcp 26550/tcp
USER 65532:65532
ENTRYPOINT ["/app/notifyd"]
CMD ["serve", "--data-dir", "/data"]

FROM gcr.io/distroless/static-debian12:nonroot AS standard
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
LABEL org.opencontainers.image.title="NotifyRelay" \
      org.opencontainers.image.description="Self-hosted notification relay service" \
      org.opencontainers.image.source="https://github.com/luoye663/NotifyRelay" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_TIME}"
WORKDIR /app
COPY --from=go-build /out/notifyd /app/notifyd
COPY --from=go-build /out/notifyd.sha256 /app/notifyd.sha256
COPY --from=go-build --chown=65532:65532 /out/data /data
COPY --from=go-build --chown=65532:65532 /out/socket /run/notifyrelay
VOLUME ["/data"]
EXPOSE 8080 26549/tcp 26550/tcp
USER nonroot:nonroot
ENTRYPOINT ["/app/notifyd"]
CMD ["serve", "--data-dir", "/data"]
