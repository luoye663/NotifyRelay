# NotifyRelay

NotifyRelay is currently at stage 0: repository and toolchain setup. No Go service or CLI is implemented yet.

## Toolchain

- Go 1.26.x (the repository records 1.26.5)
- Node.js 24 LTS
- pnpm 11.5.1 through Corepack

Versions are declared in `.tool-versions`, `.nvmrc`, `go.mod`, and `web/package.json`. Run `make bootstrap` to check them and install locked frontend dependencies.

The Go module currently uses the placeholder `github.com/yourname/notifyrelay`. Replace it in `go.mod` and future Go import paths when the actual repository location is known.

## Available Commands

```bash
make bootstrap     # check tools and install locked frontend dependencies
make fmt           # format current Go and frontend files
make lint          # run go vet and ESLint
make test          # run Go tests and Vitest
make test-race     # run Go tests with the race detector
make web-test      # run Vitest
make api-generate  # generate TypeScript types from api/openapi.yaml
make e2e           # run the Vite baseline Playwright smoke test
make check         # run stage 0 checks and the frontend build
make build         # build web/dist
make dev           # start the Vite development server
```
