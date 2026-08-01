# NotifyRelay

NotifyRelay currently provides durable SQLite storage, administrator and API Token authentication, encrypted Channel configuration, safe templates, routing rules, bearer-authenticated message ingestion, and asynchronous delivery workers with leases, retries, channel circuit breaking, and dead-letter management. Fake Provider delivery runs end to end; real provider network protocols and digest bucket flushing remain deferred.

## Toolchain

- Go 1.26.x (the repository records 1.26.5)
- Node.js 24 LTS
- pnpm 11.5.1 through Corepack

Versions are declared in `.tool-versions`, `.nvmrc`, `go.mod`, and `web/package.json`. Run `make bootstrap` to check them and install locked frontend dependencies.

The Go module currently uses the placeholder `github.com/yourname/notifyrelay`. Replace it in `go.mod` and Go import paths when the actual repository location is known.

## Run

The default bind is non-loopback. First-run setup on a non-loopback bind requires `APP_SETUP_TOKEN`; alternatively bind to loopback for local development:

```bash
go run ./cmd/notifyd serve --bind 127.0.0.1:8080 --data-dir ./data
NOTIFYRELAY_API_TARGET=http://127.0.0.1:8080 pnpm --dir web dev
```

Open the Vite URL to create the first administrator. The service creates `data/master.key` with mode `0600` unless `APP_MASTER_KEY` supplies a Base64-encoded 32-byte key.

Available service commands and endpoints include:

```bash
go run ./cmd/notifyd version
go run ./cmd/notifyd migrate status --data-dir ./data
go run ./cmd/notifyd migrate up --data-dir ./data
go run ./cmd/notifyd doctor --data-dir ./data
```

The service exposes `/healthz`, database-backed `/readyz`, the administrator API under `/api/admin/v1`, and message ingestion under `/api/v1`. `backup` remains deferred to its scheduled stage.

`make build` produces `dist/notifyd` and `dist/notifyload`. Against a fresh local database, `notifyload` bootstraps an isolated Fake Channel, Template, Route, and API Token before sending traffic; pass `--token` when using an already initialized server:

```bash
make build
./dist/notifyd serve --data-dir ./tmp/load-data
./dist/notifyload --rate 300 --duration 60s --batch-size 1
```

The load generator validates every HTTP response, queries every accepted message through the self-read API, and exits nonzero on request or verification errors.

Configuration uses `APP_BIND`, `APP_DATA_DIR`, `APP_LOG_LEVEL`, `APP_LOG_FORMAT`, `APP_PUBLIC_BASE_URL`, `APP_MASTER_KEY`, `APP_SETUP_TOKEN`, `APP_TRUSTED_PROXIES`, `APP_TIMEZONE`, and `APP_ALLOW_PRIVATE_WEBHOOK_TARGETS`, or matching `serve` flags. Flags take precedence over environment variables. Private webhook targets remain disabled by default.

## Checks

```bash
make bootstrap
make fmt
make lint
make test
make test-race
make web-test
make api-generate
make e2e
make check
make build
```
