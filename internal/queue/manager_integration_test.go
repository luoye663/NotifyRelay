package queue_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/fake"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

func TestManagerConsumesDisabledTestButLeavesNormalPending(t *testing.T) {
	db := openQueueDB(t)
	now := time.Now()
	seedRuntimeChannel(t, db, "channel", false, `{"mode":"success","delay_ms":0}`, 3, now)
	seedRuntimeDelivery(t, db, "channel", "test", "test", now)
	seedRuntimeDelivery(t, db, "channel", "normal", "normal", now)
	manager := newManager(t, db, providerWithResult{send: func(context.Context, any, providers.RenderedPayload) providers.SendResult {
		return providers.SendResult{Success: true, HTTPStatus: 200, ProviderCode: "OK"}
	}})
	startManager(t, manager)
	waitStatus(t, db, "test", "succeeded")
	assertStatus(t, db, "normal", "pending")
}

func TestQueueExpiryCleansDisabledAndBlockedChannels(t *testing.T) {
	db := openQueueDB(t)
	now := time.Now()
	seedRuntimeChannel(t, db, "disabled", false, `{}`, 3, now)
	seedRuntimeChannel(t, db, "blocked", true, `{}`, 3, now)
	if _, err := db.Write.Exec("UPDATE channels SET blocked_until_ms=? WHERE id='blocked'", now.Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	// 启动时接管既有积压，随后加入一条即将过期、尚未到重试时间的任务。
	seedRuntimeDelivery(t, db, "disabled", "old", "normal", now)
	if _, err := db.Write.Exec("UPDATE messages SET expires_at_ms=? WHERE id='message-old'", now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	manager := newManager(t, db, successProvider())
	startManager(t, manager)
	waitStatus(t, db, "old", "cancelled")
	seedRuntimeDelivery(t, db, "blocked", "later", "normal", now)
	if _, err := db.Write.Exec("UPDATE deliveries SET status='retry',available_at_ms=? WHERE id='later'", now.Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec("UPDATE messages SET expires_at_ms=? WHERE id='message-later'", time.Now().Add(200*time.Millisecond).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	manager.Wake("blocked")
	waitStatusWithin(t, db, "later", "cancelled", time.Second)
	var pending, attempts int
	if err := db.Read.QueryRow(`SELECT pending_retry_count,(SELECT count(*) FROM delivery_attempts)
	    FROM delivery_queue_counters WHERE id=1`).Scan(&pending, &attempts); err != nil || pending != 0 || attempts != 0 {
		t.Fatalf("pending=%d attempts=%d err=%v", pending, attempts, err)
	}
}

func TestProviderSendRunsOutsideWriteTransaction(t *testing.T) {
	db := openQueueDB(t)
	now := time.Now()
	seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
	seedRuntimeDelivery(t, db, "channel", "delivery", "normal", now)
	entered, release := make(chan struct{}), make(chan struct{})
	manager := newManager(t, db, providerWithResult{send: func(ctx context.Context, _ any, _ providers.RenderedPayload) providers.SendResult {
		close(entered)
		select {
		case <-release:
			return providers.SendResult{Success: true, HTTPStatus: 200, ProviderCode: "OK"}
		case <-ctx.Done():
			return providers.SendResult{Retryable: true, ProviderCode: "CONTEXT_DONE", Err: ctx.Err()}
		}
	}})
	startManager(t, manager)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("provider was not called")
	}
	writeDone := make(chan error, 1)
	go func() {
		_, err := db.Write.Exec(`INSERT INTO app_settings(key,value_json,updated_at_ms) VALUES('during_send','{}',?)`, time.Now().UnixMilli())
		writeDone <- err
	}()
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("write transaction blocked during Provider.Send")
	}
	close(release)
	waitStatus(t, db, "delivery", "succeeded")
}

func TestRateLimitAndAuthenticationFailurePersistChannelHealth(t *testing.T) {
	t.Run("429", func(t *testing.T) {
		db := openQueueDB(t)
		now := time.Now()
		seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
		// 串行通道第一条收到限流响应时，同一事务不能补领已到期的下一条。
		if _, err := db.Write.Exec("UPDATE channels SET max_concurrency=1 WHERE id='channel'"); err != nil {
			t.Fatal(err)
		}
		seedRuntimeDelivery(t, db, "channel", "delivery", "normal", now.Add(-time.Second))
		seedRuntimeDelivery(t, db, "channel", "next", "normal", now)
		manager := newManager(t, db, providerWithResult{send: func(context.Context, any, providers.RenderedPayload) providers.SendResult {
			return providers.SendResult{Retryable: true, RetryAfter: 2 * time.Minute, HTTPStatus: 429, ProviderCode: "RATE_LIMITED"}
		}})
		startManager(t, manager)
		waitStatus(t, db, "delivery", "retry")
		assertStatus(t, db, "next", "pending")
		var blocked int64
		if err := db.Read.QueryRow(`SELECT blocked_until_ms FROM channels WHERE id='channel'`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked < now.Add(90*time.Second).UnixMilli() {
			t.Fatalf("blocked_until=%d", blocked)
		}
	})
	t.Run("401", func(t *testing.T) {
		db := openQueueDB(t)
		now := time.Now()
		seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
		seedRuntimeDelivery(t, db, "channel", "delivery", "normal", now)
		manager := newManager(t, db, providerWithResult{send: func(context.Context, any, providers.RenderedPayload) providers.SendResult {
			return providers.SendResult{HTTPStatus: 401, ProviderCode: "UNAUTHORIZED"}
		}})
		startManager(t, manager)
		waitStatus(t, db, "delivery", "dead")
		var health string
		if err := db.Read.QueryRow(`SELECT health_status FROM channels WHERE id='channel'`).Scan(&health); err != nil {
			t.Fatal(err)
		}
		if health != "error" {
			t.Fatalf("health=%q", health)
		}
	})
}

func TestFiveRetryableFailuresOpenCircuit(t *testing.T) {
	db := openQueueDB(t)
	now := time.Now()
	seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
	for i := 0; i < 5; i++ {
		seedRuntimeDelivery(t, db, "channel", fmt.Sprintf("delivery-%d", i), "normal", now)
	}
	manager := newManager(t, db, providerWithResult{send: func(context.Context, any, providers.RenderedPayload) providers.SendResult {
		return providers.SendResult{Retryable: true, HTTPStatus: 503, ProviderCode: "SERVER_ERROR"}
	}})
	startManager(t, manager)
	for i := 0; i < 5; i++ {
		waitStatus(t, db, fmt.Sprintf("delivery-%d", i), "retry")
	}
	var failures int
	var blocked int64
	if err := db.Read.QueryRow(`SELECT consecutive_failures,blocked_until_ms FROM channels WHERE id='channel'`).Scan(&failures, &blocked); err != nil {
		t.Fatal(err)
	}
	if failures != 5 || blocked < now.Add(25*time.Second).UnixMilli() {
		t.Fatalf("failures=%d blocked=%d", failures, blocked)
	}
}

func TestStaleWorkerResultDoesNotChangeRuntimeHealth(t *testing.T) {
	t.Run("retryable failure is discarded", func(t *testing.T) {
		db := openQueueDB(t)
		now := time.Now()
		seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
		seedRuntimeDelivery(t, db, "channel", "stale-failure", "normal", now)
		entered, release := make(chan struct{}), make(chan struct{})
		provider := controlledProvider(entered, release)
		store := newObservedStore(storage.QueueStore{DB: db}, "stale-failure")
		manager := newManagerWithStore(t, store, provider)
		startManager(t, manager)
		waitSignal(t, entered, "stale failure Provider.Send")
		if err := store.Store.Cancel(context.Background(), "stale-failure", queue.Actor{}, time.Now()); err != nil {
			t.Fatal(err)
		}
		close(release)
		waitSignal(t, store.staleDone, "stale failure completion")
		for i := 0; i < 4; i++ {
			seedRuntimeDelivery(t, db, "channel", fmt.Sprintf("valid-failure-%d", i), "normal", time.Now())
		}
		manager.Wake("channel")
		for i := 0; i < 4; i++ {
			waitStatus(t, db, fmt.Sprintf("valid-failure-%d", i), "retry")
		}
		assertChannelFailures(t, db, 4, false)
	})

	t.Run("success is discarded", func(t *testing.T) {
		db := openQueueDB(t)
		now := time.Now()
		seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
		entered, release := make(chan struct{}), make(chan struct{})
		provider := controlledProvider(entered, release)
		store := newObservedStore(storage.QueueStore{DB: db}, "stale-success")
		manager := newManagerWithStore(t, store, provider)
		startManager(t, manager)
		for i := 0; i < 2; i++ {
			seedRuntimeDelivery(t, db, "channel", fmt.Sprintf("initial-failure-%d", i), "normal", time.Now())
		}
		manager.Wake("channel")
		for i := 0; i < 2; i++ {
			id := fmt.Sprintf("initial-failure-%d", i)
			waitStatus(t, db, id, "retry")
			if err := store.Store.Cancel(context.Background(), id, queue.Actor{}, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		assertChannelFailures(t, db, 2, false)
		seedRuntimeDelivery(t, db, "channel", "stale-success", "normal", time.Now())
		manager.Wake("channel")
		waitSignal(t, entered, "stale success Provider.Send")
		if err := store.Store.Cancel(context.Background(), "stale-success", queue.Actor{}, time.Now()); err != nil {
			t.Fatal(err)
		}
		close(release)
		waitSignal(t, store.staleDone, "stale success completion")
		seedRuntimeDelivery(t, db, "channel", "final-failure", "normal", time.Now())
		manager.Wake("channel")
		waitStatus(t, db, "final-failure", "retry")
		assertChannelFailures(t, db, 3, false)
	})
}

func TestIdleSchedulerWaitsForWakeAndPreservesLowRateBurst(t *testing.T) {
	db := openQueueDB(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
	if _, err := db.Write.Exec(`UPDATE channels SET rate_per_second=.25,burst=1,max_concurrency=1 WHERE id='channel'`); err != nil {
		t.Fatal(err)
	}
	store := newClaimObservedStore(storage.QueueStore{DB: db})
	manager := newManagerWithStoreClock(t, store, successProvider(), clock.Fixed{Time: now})
	startManager(t, manager)
	select {
	case <-store.idleCheck:
		t.Fatal("idle channel performed an unnecessary scheduling query")
	case <-time.After(200 * time.Millisecond):
	}
	started := time.Now()
	seedRuntimeDelivery(t, db, "channel", "after-idle", "normal", now)
	manager.Wake("channel")
	waitStatusWithin(t, db, "after-idle", "succeeded", 500*time.Millisecond)
	if elapsed := time.Since(started); elapsed >= 500*time.Millisecond {
		t.Fatalf("idle burst delivery took %v", elapsed)
	}
}

// 在读出空通道后、调度器切换前提交一条投递。旧调度器尚不认识该通道。
func TestReloadKeepsWakeAfterIdleSnapshot(t *testing.T) {
	db := openQueueDB(t)
	store := newClaimObservedStore(storage.QueueStore{DB: db})
	m := newManagerWithStore(t, store, successProvider())
	startManager(t, m)
	now := time.Now()
	seedRuntimeChannel(t, db, "new", true, `{"mode":"success","delay_ms":0}`, 3, now)
	store.afterList = func() {
		seedRuntimeDelivery(t, db, "new", "incoming", "normal", now)
		m.Wake("new")
	}
	if err := m.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, db, "incoming", "succeeded")
}

// 热更新时旧调度器的发送仍在执行。新调度器检查过空队列后，旧结果才转为重试。
func TestReloadSchedulesRetryOfPreviousWorker(t *testing.T) {
	db := openQueueDB(t)
	now := time.Now()
	seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
	if _, err := db.Write.Exec("UPDATE channels SET max_concurrency=1 WHERE id='channel'"); err != nil {
		t.Fatal(err)
	}
	seedRuntimeDelivery(t, db, "channel", "retry", "normal", now)
	store := newClaimObservedStore(storage.QueueStore{DB: db})
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var attempts atomic.Int32
	m := newManagerWithStore(t, store, providerWithResult{send: func(context.Context, any, providers.RenderedPayload) providers.SendResult {
		if attempts.Add(1) == 1 {
			close(started)
			<-release
			return providers.SendResult{Retryable: true, HTTPStatus: 503}
		}
		return providers.SendResult{Success: true}
	}})
	startManager(t, m)
	waitSignal(t, started, "first delivery")
	if err := m.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitSignal(t, store.idleCheck, "reloaded scheduler")
	unblock()
	waitStatusWithin(t, db, "retry", "succeeded", 3*time.Second)
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts=%d", got)
	}
}

func TestPartialClaimReturnsUnusedBurst(t *testing.T) {
	db := openQueueDB(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
	if _, err := db.Write.Exec(`UPDATE channels SET rate_per_second=.25,burst=3,max_concurrency=3 WHERE id='channel'`); err != nil {
		t.Fatal(err)
	}
	seedRuntimeDelivery(t, db, "channel", "first", "normal", now)
	store := newClaimObservedStore(storage.QueueStore{DB: db})
	releaseFirstClaim := store.blockFirstClaim()
	manager := newManagerWithStoreClock(t, store, successProvider(), clock.Fixed{Time: now})
	startManager(t, manager)
	if count := waitClaim(t, store.claimed, "first partial claim"); count != 1 {
		t.Fatalf("first claim count = %d, want 1", count)
	}
	seedRuntimeDelivery(t, db, "channel", "second", "normal", now)
	seedRuntimeDelivery(t, db, "channel", "third", "normal", now)
	close(releaseFirstClaim)
	if count := waitClaim(t, store.claimed, "remaining burst claim"); count != 2 {
		t.Fatalf("second claim count = %d, want 2", count)
	}
	waitStatusWithin(t, db, "second", "succeeded", 500*time.Millisecond)
	waitStatusWithin(t, db, "third", "succeeded", 500*time.Millisecond)
}

func TestClaimErrorReturnsReservedBurst(t *testing.T) {
	db := openQueueDB(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
	if _, err := db.Write.Exec(`UPDATE channels SET rate_per_second=.25,burst=1,max_concurrency=1 WHERE id='channel'`); err != nil {
		t.Fatal(err)
	}
	seedRuntimeDelivery(t, db, "channel", "after-error", "normal", now)
	store := &firstClaimErrorStore{Store: storage.QueueStore{DB: db}, failed: make(chan struct{})}
	manager := newManagerWithStoreClock(t, store, successProvider(), clock.Fixed{Time: now})
	startManager(t, manager)
	waitSignal(t, store.failed, "injected ClaimDue error")
	waitStatusWithin(t, db, "after-error", "succeeded", 500*time.Millisecond)
}

type firstClaimErrorStore struct {
	queue.Store
	mu     sync.Mutex
	failed chan struct{}
	done   bool
}

func (s *firstClaimErrorStore) ClaimDue(ctx context.Context, channelID, owner string, limit int, now, leaseUntil time.Time) ([]queue.ClaimedDelivery, error) {
	s.mu.Lock()
	if !s.done {
		s.done = true
		close(s.failed)
		s.mu.Unlock()
		return nil, errors.New("injected claim failure")
	}
	s.mu.Unlock()
	return s.Store.ClaimDue(ctx, channelID, owner, limit, now, leaseUntil)
}

type claimObservedStore struct {
	afterList func()
	queue.Store
	mu                sync.Mutex
	idleCheck         chan struct{}
	claimed           chan int
	firstClaimRelease <-chan struct{}
	firstClaimBlocked bool
}

func newClaimObservedStore(store queue.Store) *claimObservedStore {
	return &claimObservedStore{Store: store, idleCheck: make(chan struct{}, 1), claimed: make(chan int, 8)}
}

func (s *claimObservedStore) ListChannels(ctx context.Context) ([]queue.Channel, error) {
	ch, err := s.Store.ListChannels(ctx)
	if s.afterList != nil && err == nil {
		s.afterList()
	}
	return ch, err
}

func (s *claimObservedStore) blockFirstClaim() chan struct{} {
	release := make(chan struct{})
	s.firstClaimRelease = release
	return release
}

func (s *claimObservedStore) ClaimDue(ctx context.Context, channelID, owner string, limit int, now, leaseUntil time.Time) ([]queue.ClaimedDelivery, error) {
	items, err := s.Store.ClaimDue(ctx, channelID, owner, limit, now, leaseUntil)
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		s.claimed <- len(items)
		s.mu.Lock()
		release := s.firstClaimRelease
		shouldBlock := release != nil && !s.firstClaimBlocked
		if shouldBlock {
			s.firstClaimBlocked = true
		}
		s.mu.Unlock()
		if shouldBlock {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return items, nil
	}
	return items, nil
}

func (s *claimObservedStore) NextWake(ctx context.Context, channel string, now time.Time) (time.Time, bool, error) {
	next, ok, err := s.Store.NextWake(ctx, channel, now)
	if err == nil && !ok {
		select {
		case s.idleCheck <- struct{}{}:
		default:
		}
	}
	return next, ok, err
}

func successProvider() providerWithResult {
	return providerWithResult{send: func(context.Context, any, providers.RenderedPayload) providers.SendResult {
		return providers.SendResult{Success: true, HTTPStatus: 200, ProviderCode: "OK"}
	}}
}

func waitClaim(t *testing.T, claims <-chan int, name string) int {
	t.Helper()
	select {
	case count := <-claims:
		return count
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("timed out waiting for %s", name)
		return 0
	}
}

type observedStore struct {
	queue.Store
	staleID   string
	staleDone chan struct{}
	once      sync.Once
}

func newObservedStore(store queue.Store, staleID string) *observedStore {
	return &observedStore{Store: store, staleID: staleID, staleDone: make(chan struct{})}
}

func (s *observedStore) Complete(ctx context.Context, completion queue.Completion) (bool, error) {
	updated, err := s.Store.Complete(ctx, completion)
	if completion.DeliveryID == s.staleID {
		s.once.Do(func() { close(s.staleDone) })
	}
	return updated, err
}

func controlledProvider(entered chan<- struct{}, release <-chan struct{}) providerWithResult {
	var once sync.Once
	return providerWithResult{send: func(ctx context.Context, _ any, payload providers.RenderedPayload) providers.SendResult {
		id, _ := payload.Value.(map[string]any)["id"].(string)
		if strings.HasPrefix(id, "stale-") {
			once.Do(func() { close(entered) })
			select {
			case <-release:
			case <-ctx.Done():
				return providers.SendResult{Retryable: true, ProviderCode: "CONTEXT_DONE", Err: ctx.Err()}
			}
			if id == "stale-success" {
				return providers.SendResult{Success: true, HTTPStatus: 200, ProviderCode: "OK"}
			}
		}
		return providers.SendResult{Retryable: true, HTTPStatus: 503, ProviderCode: "SERVER_ERROR"}
	}}
}

func waitSignal(t *testing.T, signal <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", name)
	}
}

func assertChannelFailures(t *testing.T, db *storage.Database, want int, blocked bool) {
	t.Helper()
	var failures int
	var blockedUntil sql.NullInt64
	if err := db.Read.QueryRow(`SELECT consecutive_failures,blocked_until_ms FROM channels WHERE id='channel'`).Scan(&failures, &blockedUntil); err != nil {
		t.Fatal(err)
	}
	if failures != want || blockedUntil.Valid != blocked {
		t.Fatalf("channel failures=%d blocked=%v, want failures=%d blocked=%v", failures, blockedUntil.Valid, want, blocked)
	}
}

type providerWithResult struct {
	send func(context.Context, any, providers.RenderedPayload) providers.SendResult
}

func (providerWithResult) Type() string                             { return "fake" }
func (providerWithResult) Definition() providers.ProviderDefinition { return fake.New().Definition() }
func (providerWithResult) DecodeConfig(v []byte, s map[string]string) (any, error) {
	return fake.New().DecodeConfig(v, s)
}
func (providerWithResult) ValidateConfig(ctx context.Context, v any) error {
	return fake.New().ValidateConfig(ctx, v)
}
func (providerWithResult) MigrateConfig(ctx context.Context, v int, b []byte) ([]byte, int, error) {
	return fake.New().MigrateConfig(ctx, v, b)
}
func (providerWithResult) Render(ctx context.Context, i providers.RenderInput, c providers.CompiledTemplate) (providers.RenderedPayload, error) {
	return fake.New().Render(ctx, i, c)
}
func (p providerWithResult) Send(ctx context.Context, c any, v providers.RenderedPayload) providers.SendResult {
	return p.send(ctx, c, v)
}

func openQueueDB(t *testing.T) *storage.Database {
	t.Helper()
	db, err := storage.OpenWith(t.Context(), t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
func newManager(t *testing.T, db *storage.Database, p providers.Provider) *queue.Manager {
	t.Helper()
	return newManagerWithStore(t, storage.QueueStore{DB: db}, p)
}
func newManagerWithStore(t *testing.T, store queue.Store, p providers.Provider) *queue.Manager {
	t.Helper()
	return newManagerWithStoreClock(t, store, p, clock.System{})
}
func newManagerWithStoreClock(t *testing.T, store queue.Store, p providers.Provider, timeSource clock.Clock) *queue.Manager {
	t.Helper()
	registry := providers.NewRegistry()
	if err := registry.Register(p); err != nil {
		t.Fatal(err)
	}
	managerKey, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return queue.NewManager(store, registry, managerKey, timeSource, ids.NewULIDGenerator(), slog.New(slog.NewTextHandler(io.Discard, nil)), func(d time.Duration) time.Duration { return d })
}
func startManager(t *testing.T, m *queue.Manager) {
	t.Helper()
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := m.Close(ctx); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
}
func seedRuntimeChannel(t *testing.T, db *storage.Database, id string, enabled bool, config string, max int, now time.Time) {
	t.Helper()
	flag := 0
	if enabled {
		flag = 1
	}
	_, err := db.Write.Exec(`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES(?,?,'fake',?,?,100,100,8,1000,?,?,?)`, id, id, flag, config, max, now.UnixMilli(), now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
}
func seedRuntimeDelivery(t *testing.T, db *storage.Database, channel, id, kind string, now time.Time) {
	t.Helper()
	message := "message-" + id
	_, err := db.Write.Exec(`INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,'body','routed',?,?,?)`, message, message, now.UnixMilli(), now.UnixMilli(), now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]string{"id": id})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,'fake',1,'pending',?,'hash',3,?,?,?)`, id, message, channel, kind, channel, string(payload), now.UnixMilli(), now.UnixMilli(), now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
}
func waitStatus(t *testing.T, db *storage.Database, id, want string) {
	t.Helper()
	waitStatusWithin(t, db, id, want, 2*time.Second)
}
func waitStatusWithin(t *testing.T, db *storage.Database, id, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			var got string
			_ = db.Read.QueryRow(`SELECT status FROM deliveries WHERE id=?`, id).Scan(&got)
			t.Fatalf("status=%q, want %q", got, want)
		case <-ticker.C:
			var got string
			if db.Read.QueryRow(`SELECT status FROM deliveries WHERE id=?`, id).Scan(&got) == nil && got == want {
				return
			}
		}
	}
}
func assertStatus(t *testing.T, db *storage.Database, id, want string) {
	t.Helper()
	var got string
	if err := db.Read.QueryRow(`SELECT status FROM deliveries WHERE id=?`, id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("status=%q, want %q", got, want)
	}
}

type countingProvider struct {
	fake.Provider
	decoded atomic.Int32
}

func (p *countingProvider) DecodeConfig(raw []byte, secrets map[string]string) (any, error) {
	p.decoded.Add(1)
	return p.Provider.DecodeConfig(raw, secrets)
}

func TestRuntimeConfigSharedUntilReload(t *testing.T) {
	db := openQueueDB(t)
	now := time.Now()
	seedRuntimeChannel(t, db, "channel", true, `{"mode":"success","delay_ms":0}`, 3, now)
	for i := range 8 {
		seedRuntimeDelivery(t, db, "channel", fmt.Sprint(i), "normal", now)
	}
	p := &countingProvider{}
	m := newManager(t, db, p)
	startManager(t, m)
	for i := range 8 {
		waitStatus(t, db, fmt.Sprint(i), "succeeded")
	}
	if got := p.decoded.Load(); got != 1 {
		t.Fatalf("decode count=%d", got)
	}
	if _, err := db.Write.Exec(`UPDATE channels SET config_json='{"mode":"permanent_failure","delay_ms":0}',config_version=config_version+1 WHERE id='channel'`); err != nil {
		t.Fatal(err)
	}
	if err := m.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	seedRuntimeDelivery(t, db, "channel", "after", "normal", now)
	m.Wake("channel")
	waitStatus(t, db, "after", "dead")
	if got := p.decoded.Load(); got != 2 {
		t.Fatalf("decode count after reload=%d", got)
	}
}
