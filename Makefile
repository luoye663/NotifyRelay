.PHONY: bootstrap fmt fmt-check lint test test-race web-test e2e api-generate api-check security-check check build dev docker-build clean

bootstrap: ## Check toolchain and install frontend dependencies
	./scripts/check-toolchain.sh
	corepack enable
	pnpm --dir=web install --frozen-lockfile

fmt: ## Format Go and frontend sources
	@files="$$(find cmd internal -type f -name '*.go')"; if [ -n "$$files" ]; then gofmt -w $$files; fi
	pnpm --dir=web run format

fmt-check: ## Check formatting without changing files
	@test -z "$$(gofmt -l cmd internal)"
	pnpm --dir=web run format:check

lint: ## Run Go vet and frontend lint
	go vet ./...
	pnpm --dir=web run lint

test: ## Run backend and frontend tests
	go test ./...
	pnpm --dir=web run test --run

test-race: ## Run Go tests with the race detector
	go test -race ./...

web-test: ## Run frontend tests
	pnpm --dir=web run test --run

e2e: ## Run Playwright smoke tests
	pnpm --dir=web run e2e

api-generate: ## Generate TypeScript types from OpenAPI
	pnpm --dir=web run api:generate

api-check: ## Check generated API types without changing files
	pnpm --dir=web run api:check

security-check: ## Check reachable Go and production frontend vulnerabilities
	govulncheck ./...
	pnpm --dir=web audit --prod

check: fmt-check lint test-race web-test api-check ## Run all stage-zero checks
	pnpm --dir=web run build

build: ## Build the stage-zero frontend artifact
	pnpm --dir=web run build
	mkdir -p dist
	go build -o dist/notifyd ./cmd/notifyd
	go build -o dist/notifyload ./cmd/notifyload
	go build -o dist/notifybench ./cmd/notifybench

dev: ## Start the Vite development server
	pnpm --dir=web run dev

docker-build: ## Build the container once Dockerfile is introduced
	@test -f Dockerfile || { echo "Dockerfile is not available in stage 0" >&2; exit 2; }
	docker build -t notifyrelay:dev .

clean: ## Remove generated artifacts
	rm -rf dist web/dist web/coverage test-results playwright-report
