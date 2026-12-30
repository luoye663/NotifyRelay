.PHONY: generate-push build-server test-go test-postgres vet-go vuln-go bootstrap fmt fmt-check lint test test-race web-test web-build security-check check build run-api run-web docker-build clean

VERSION ?= $(shell git describe --tags --exact-match 2>/dev/null || printf dev)
COMMIT ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || printf unknown)
BUILD_TIME ?= $(shell date -u +'%Y-%m-%dT%H:%M:%SZ' 2>/dev/null || printf unknown)
GO_METADATA = -s -w -X github.com/luoye663/NotifyRelay/internal/buildinfo.Version=$(VERSION) -X github.com/luoye663/NotifyRelay/internal/buildinfo.Commit=$(COMMIT) -X github.com/luoye663/NotifyRelay/internal/buildinfo.BuildTime=$(BUILD_TIME)

GO_LDFLAGS = $(GO_METADATA) -X github.com/luoye663/NotifyRelay/internal/update.PublicKeys=$(UPDATE_PUBLIC_KEYS)
SQLITE_DRIVER ?= cgo
SERVER_OUTPUT ?= dist/notifyd
ifeq ($(SQLITE_DRIVER),cgo)
GO_CFLAGS = CGO_CFLAGS='-O2 -g -DSQLITE_DQS=0'
GO_SQLITE_ENV = CGO_ENABLED=1 $(GO_CFLAGS)
GO_SQLITE_TAGS = -tags sqlite_fts5,sqlite_omit_load_extension,netgo,osusergo
ifeq ($(shell go env GOOS),linux)
GO_LDFLAGS += -linkmode external -extldflags -static
endif
else ifeq ($(SQLITE_DRIVER),purego)
GO_SQLITE_ENV = CGO_ENABLED=0
else
$(error SQLITE_DRIVER must be cgo or purego)
endif

generate-push: ## Regenerate Go types from the push Protobuf schema
	protoc --go_out=. --go_opt=module=github.com/luoye663/NotifyRelay api/push/v1/push.proto api/agent/v4/agent.proto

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

vet-go:
	$(GO_SQLITE_ENV) go vet $(GO_SQLITE_TAGS) ./...

lint: vet-go ## Run Go vet and frontend lint
	pnpm --dir=web run lint

test-go:
	$(GO_SQLITE_ENV) go test $(GO_SQLITE_TAGS) ./...

# 核心用例按业务分组。只在每个测试新建的独立 PostgreSQL 数据库中运行。
PG_CORE_TESTS = Postgres SignalContextShutsDownServer AdminQueryInjectionInputs SetupOnlyOnce TokenVaultUnlock \
	ShortIDOwnership DirectShortIDs DirectConfigurationErrors DirectIdempotency MultipleChannelsSecret DisableCancels WriterIdempotency IngestGroup PendingCounterTracks PendingCounterEnforces \
	DisabledChannelsAreSkipped NotificationChannelsFromSetup DigestMaxOpenAtomicRace DigestDropOldest DigestMixedRetries DigestConcurrent1500 SeedCloneVersionAndArchive \
	FlusherCreatesExactlyOne ClaimLimitRecovery ClaimDueIsExclusive ClaimOrderAndBatch RateLimitAndAuthenticationFailure \
	ExistingInstallQueueMigration QueueSchedule IdleSchedulerWaits ReloadKeepsWake ReloadSchedulesRetry CompleteAndClaim ConcurrentChannelCompletions GroupedCycleIsolates AgentRefillRequires RetryCancelReplay DeadLetter RecoverExpiredMarks \
	ExpiredBacklogIsBounded QueueExpiryCleans DisabledChannelClaimsOnlyTest RecoverExpiredCancels DeliveryListCursor ManagementMessage ManagementSettingsTurnstile TrendBuckets DashboardCounts RuntimeStoreRecords \
	RouteSetConcurrent RouteSetPreviewAndPublish RouteSetCanvasLayout DistributedDelivery RegistrationRotation EmbeddedPortRollback \
	CrashRecovery DisableResumeAndRebind InboxWindowAndReceipt ReceiptBatchIsolation TLSMaxPushAndReplay RetentionDigestOutcomes RetentionDeletesInBatches
empty :=
space := $(empty) $(empty)
test-postgres:
	@test -n "$$NOTIFYRELAY_TEST_POSTGRES" || { echo "Set NOTIFYRELAY_TEST_POSTGRES to a test PostgreSQL URL"; exit 1; }
	$(GO_SQLITE_ENV) go test $(GO_SQLITE_TAGS) -p 4 -count=1 -timeout=3m -run '^Test($(subst $(space),|,$(strip $(PG_CORE_TESTS))))' \
		./internal/config ./internal/storage ./internal/ingest ./internal/httpapi/public ./internal/digest ./internal/agent ./internal/push \
		./internal/maintenance ./internal/update ./internal/app ./internal/auth ./internal/channels ./internal/queue ./internal/templates

test: test-go ## Run backend and frontend tests
	pnpm --dir=web run test --run

test-race: ## Run Go tests with the race detector
	CGO_ENABLED=1 $(GO_CFLAGS) go test $(GO_SQLITE_TAGS) -race ./...

web-test: ## Run frontend tests
	pnpm --dir=web run test --run

web-build: ## Build the production frontend
	pnpm --dir=web run build

vuln-go:
	$(GO_SQLITE_ENV) govulncheck $(GO_SQLITE_TAGS) ./...

security-check: vuln-go ## Check reachable Go and production frontend vulnerabilities
	pnpm --dir=web audit --prod

check: fmt-check lint test test-race web-build ## Run all required checks without changing source files

build-server: ## Build notifyd using the existing embedded web assets
	mkdir -p $(dir $(SERVER_OUTPUT))
	$(GO_SQLITE_ENV) go build $(GO_SQLITE_TAGS) -trimpath -ldflags '$(GO_LDFLAGS)' -o $(SERVER_OUTPUT) ./cmd/notifyd

build: web-build ## Build release binaries with embedded web assets and checksums
	$(MAKE) build-server
	CGO_ENABLED=0 go build -trimpath -ldflags '$(GO_METADATA)' -o dist/notifyload ./cmd/notifyload
	CGO_ENABLED=0 go build -trimpath -ldflags '$(GO_METADATA)' -o dist/notifypush ./cmd/notifypush
	$(GO_SQLITE_ENV) go build $(GO_SQLITE_TAGS) -trimpath -ldflags '$(GO_LDFLAGS)' -o dist/notifybench ./cmd/notifybench
	sha256sum dist/notifyd dist/notifyload dist/notifybench dist/notifypush > dist/SHA256SUMS

run-api: ## Start the Go API development server
	$(GO_SQLITE_ENV) go run $(GO_SQLITE_TAGS) ./cmd/notifyd serve --bind 127.0.0.1:26548 --data-dir ./data

run-web: ## Start the Vite development server
	NOTIFYRELAY_API_TARGET=http://127.0.0.1:26548 pnpm --dir=web run dev

docker-build: ## Build the production container
	docker build --build-arg VERSION='$(VERSION)' --build-arg COMMIT='$(COMMIT)' --build-arg BUILD_TIME='$(BUILD_TIME)' --build-arg UPDATE_PUBLIC_KEYS='$(UPDATE_PUBLIC_KEYS)' -t notifyrelay:dev .

clean: ## Remove generated artifacts
	rm -rf dist web/coverage
	find web/dist -mindepth 1 ! -name 'embed-placeholder.txt' -delete 2>/dev/null || true
