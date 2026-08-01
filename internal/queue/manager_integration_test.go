package queue_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/fake"
	"github.com/yourname/notifyrelay/internal/queue"
	"github.com/yourname/notifyrelay/internal/secrets"
	"github.com/yourname/notifyrelay/internal/storage/sqlite"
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
		seedRuntimeDelivery(t, db, "channel", "delivery", "normal", now)
		manager := newManager(t, db, providerWithResult{send: func(context.Context, any, providers.RenderedPayload) providers.SendResult {
			return providers.SendResult{Retryable: true, RetryAfter: 2 * time.Minute, HTTPStatus: 429, ProviderCode: "RATE_LIMITED"}
		}})
		startManager(t, manager)
		waitStatus(t, db, "delivery", "retry")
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

func openQueueDB(t *testing.T) *sqlite.Database {
	t.Helper()
	db, err := sqlite.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
func newManager(t *testing.T, db *sqlite.Database, p providers.Provider) *queue.Manager {
	t.Helper()
	registry := providers.NewRegistry()
	if err := registry.Register(p); err != nil {
		t.Fatal(err)
	}
	managerKey, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return queue.NewManager(sqlite.QueueStore{DB: db}, registry, managerKey, clock.System{}, ids.NewULIDGenerator(), slog.New(slog.NewTextHandler(io.Discard, nil)), func(d time.Duration) time.Duration { return d })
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
func seedRuntimeChannel(t *testing.T, db *sqlite.Database, id string, enabled bool, config string, max int, now time.Time) {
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
func seedRuntimeDelivery(t *testing.T, db *sqlite.Database, channel, id, kind string, now time.Time) {
	t.Helper()
	message := "message-" + id
	_, err := db.Write.Exec(`INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,'body','routed',?,?,?)`, message, message, now.UnixMilli(), now.UnixMilli(), now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,'fake',1,'pending','{}','hash',3,?,?,?)`, id, message, channel, kind, channel, now.UnixMilli(), now.UnixMilli(), now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
}
func waitStatus(t *testing.T, db *sqlite.Database, id, want string) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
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
func assertStatus(t *testing.T, db *sqlite.Database, id, want string) {
	t.Helper()
	var got string
	if err := db.Read.QueryRow(`SELECT status FROM deliveries WHERE id=?`, id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("status=%q, want %q", got, want)
	}
}
