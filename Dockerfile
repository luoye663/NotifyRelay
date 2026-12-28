# syntax=docker/dockerfile:1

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
RUN mkdir -p /out/data /out/socket

FROM gcr.io/distroless/static-debian12:nonroot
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
