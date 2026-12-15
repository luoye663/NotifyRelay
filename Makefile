.PHONY: bootstrap fmt fmt-check lint test test-race web-test web-build web-dev e2e api-generate api-check security-check check build dev docker-build clean

VERSION ?= dev
COMMIT ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || printf unknown)
BUILD_TIME ?= unknown
GO_LDFLAGS = -s -w -X github.com/luoye663/NotifyRelay/internal/buildinfo.Version=$(VERSION) -X github.com/luoye663/NotifyRelay/internal/buildinfo.Commit=$(COMMIT) -X github.com/luoye663/NotifyRelay/internal/buildinfo.BuildTime=$(BUILD_TIME)

bootstrap: ## Check toolchain and install frontend dependencies
	./scripts/check-toolchain.sh
	corepack enable
	pnpm --dir=web install --frozen-lockfile

fmt: ## Format Go and frontend sources
	@files="$$(find cmd internal web -type f -name '*.go')"; if [ -n "$$files" ]; then gofmt -w $$files; fi
	pnpm --dir=web run format

fmt-check: ## Check formatting without changing files
	@test -z "$$(gofmt -l cmd internal web)"
	pnpm --dir=web run format:check

lint: ## Run Go vet and frontend lint
	go vet ./...
	pnpm --dir=web run lint

test: ## Run backend and frontend tests
	go test ./...
	pnpm --dir=web run test --run

test-race: ## Run Go tests with the race detector
	go test -race ./internal/...

web-test: ## Run frontend tests
	pnpm --dir=web run test --run

web-build: ## Build the production frontend
	pnpm --dir=web run build

e2e: ## Run Playwright tests against an isolated service
	pnpm --dir=web run e2e

api-generate: ## Generate TypeScript types from OpenAPI
	pnpm --dir=web run api:generate

api-check: ## Check generated API types without changing files
	pnpm --dir=web run api:check

security-check: ## Check reachable Go and production frontend vulnerabilities
	govulncheck ./...
	pnpm --dir=web audit --prod

check: fmt-check lint test test-race api-check web-build ## Run all required checks without changing source files

build: web-build ## Build release binaries with embedded web assets and checksums
	mkdir -p dist
	CGO_ENABLED=0 go build -trimpath -ldflags '$(GO_LDFLAGS)' -o dist/notifyd ./cmd/notifyd
	CGO_ENABLED=0 go build -trimpath -ldflags '$(GO_LDFLAGS)' -o dist/notifyload ./cmd/notifyload
	CGO_ENABLED=0 go build -trimpath -ldflags '$(GO_LDFLAGS)' -o dist/notifybench ./cmd/notifybench
	sha256sum dist/notifyd dist/notifyload dist/notifybench > dist/SHA256SUMS

run-api: ## Start the Go API development server
	go run ./cmd/notifyd serve --bind 127.0.0.1:26548 --data-dir ./data

run-web: ## Start the Vite development server
	NOTIFYRELAY_API_TARGET=http://127.0.0.1:26548 pnpm --dir=web run dev

run-web-next: ## Start the React (web-next) Vite development server
	NOTIFYRELAY_API_TARGET=http://127.0.0.1:26548 pnpm --dir=web-next run dev

web-next-build: ## Build the React (web-next) frontend
	pnpm --dir=web-next run build

web-next-test: ## Run React (web-next) unit tests
	pnpm --dir=web-next run test --run

docker-build: ## Build the production container
	docker build --build-arg VERSION='$(VERSION)' --build-arg COMMIT='$(COMMIT)' --build-arg BUILD_TIME='$(BUILD_TIME)' -t notifyrelay:dev .

clean: ## Remove generated artifacts
	rm -rf dist web/dist web/coverage test-results playwright-report
