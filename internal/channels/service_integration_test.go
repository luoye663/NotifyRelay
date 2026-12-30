package channels_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

type sequenceIDs struct {
	mu   sync.Mutex
	next int
}

func (g *sequenceIDs) New() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.next++
	return fmt.Sprintf("stage5-%04d", g.next), nil
}

type fixture struct {
	service *channels.Service
	db      *storage.Database
	manager *secrets.Manager
	actor   channels.Actor
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	db, err := storage.OpenWith(context.Background(), t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	manager, err := secrets.NewManager([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	service := channels.NewService(storage.ChannelStore{DB: db}, builtin.MustRegistry(), manager, clock.Fixed{Time: time.Date(2026, 8, 1, 6, 30, 0, 0, time.UTC)}, &sequenceIDs{})
	return fixture{service: service, db: db, manager: manager, actor: channels.Actor{ID: "admin-1", RequestID: "request-stage5", IPAddress: "127.0.0.1"}}
}

func telegramInput(name, token, chat string) channels.CreateInput {
	return channels.CreateInput{Name: name, ProviderType: "telegram", Config: map[string]any{"bot_token": token, "chat_id": chat}}
}

func TestMultipleChannelsSecretLifecycleAndHealthReset(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	first, err := f.service.Create(ctx, telegramInput("alerts primary", "secret-token-one", "chat-1"), f.actor)
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.service.Create(ctx, telegramInput("alerts backup", "secret-token-two", "chat-2"), f.actor)
	if err != nil {
		t.Fatal(err)
	}
	if first.Enabled || second.Enabled || first.ID == second.ID {
		t.Fatalf("unexpected channels: %#v %#v", first, second)
	}
	if first.Secrets["bot_token"].Masked != "********" || !first.Secrets["bot_token"].IsSet {
		t.Fatalf("secret mask = %#v", first.Secrets)
	}
	listed, err := f.service.List(ctx)
	if err != nil || len(listed) != 2 {
		t.Fatalf("List() = %d, %v", len(listed), err)
	}
	encoded, _ := json.Marshal(listed)
	if strings.Contains(string(encoded), "secret-token") {
		t.Fatalf("list leaked secret: %s", encoded)
	}

	var version int
	var nonce, ciphertext []byte
	if err := f.db.Read.QueryRowContext(ctx, `SELECT cipher_version,nonce,ciphertext FROM channel_secrets WHERE channel_id=?`, first.ID).Scan(&version, &nonce, &ciphertext); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ciphertext), "secret-token-one") {
		t.Fatal("ciphertext contains plaintext")
	}
	values, err := f.manager.Decrypt(secrets.Ciphertext{Version: version, Nonce: nonce, Ciphertext: ciphertext}, secrets.ChannelAAD(first.ID, first.ProviderType))
	if err != nil || values["bot_token"] != "secret-token-one" {
		t.Fatalf("decrypt = %#v, %v", values, err)
	}
	if _, err := f.manager.Decrypt(secrets.Ciphertext{Version: version, Nonce: nonce, Ciphertext: ciphertext}, secrets.ChannelAAD(second.ID, first.ProviderType)); err == nil {
		t.Fatal("ciphertext accepted wrong channel AAD")
	}

	if _, err := f.db.Write.ExecContext(ctx, `UPDATE channels SET health_status='error',consecutive_failures=4,blocked_until_ms=? WHERE id=?`, time.Now().Add(time.Hour).UnixMilli(), first.ID); err != nil {
		t.Fatal(err)
	}
	kept, err := f.service.Update(ctx, first.ID, channels.UpdateInput{Config: map[string]any{"bot_token": "", "chat_id": "chat-1"}}, f.actor)
	if err != nil {
		t.Fatal(err)
	}
	if kept.ConfigVersion != 1 {
		t.Fatalf("empty secret changed config version: %d", kept.ConfigVersion)
	}

	replaced, err := f.service.Update(ctx, first.ID, channels.UpdateInput{Config: map[string]any{"bot_token": "secret-token-new", "chat_id": "chat-new"}}, f.actor)
	if err != nil {
		t.Fatal(err)
	}
	if replaced.ConfigVersion != 2 || replaced.Health.Status != "unknown" || replaced.Health.ConsecutiveFailures != 0 || replaced.Health.BlockedUntil != nil {
		t.Fatalf("update did not reset health: %#v", replaced)
	}
	stored, err := f.service.Get(ctx, first.ID)
	if err != nil || stored.Config["chat_id"] != "chat-new" || !stored.Secrets["bot_token"].IsSet {
		t.Fatalf("stored = %#v, %v", stored, err)
	}

	before := stored.ConfigVersion
	if _, err := f.service.Update(ctx, first.ID, channels.UpdateInput{Config: map[string]any{"chat_id": "chat-new"}, ClearSecretKeys: []string{"bot_token"}}, f.actor); err == nil {
		t.Fatal("required secret clear succeeded")
	}
	after, err := f.service.Get(ctx, first.ID)
	if err != nil || after.ConfigVersion != before || !after.Secrets["bot_token"].IsSet {
		t.Fatalf("failed clear changed channel: %#v, %v", after, err)
	}
	smtp, err := f.service.Create(ctx, channels.CreateInput{Name: "mail", ProviderType: "smtp", Config: map[string]any{"host": "smtp.example.com", "port": 587, "security": "starttls", "username": "relay", "password": "mail-secret", "from_address": "relay@example.com", "to": []string{"ops@example.com"}}}, f.actor)
	if err != nil {
		t.Fatal(err)
	}
	cleared, err := f.service.Update(ctx, smtp.ID, channels.UpdateInput{Config: smtp.Config, ClearSecretKeys: []string{"password"}}, f.actor)
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Secrets["password"].IsSet || cleared.ConfigVersion != 2 {
		t.Fatalf("optional secret was not cleared: %#v", cleared)
	}

	var total, leaked int
	if err := f.db.Read.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE summary_json LIKE ?) FROM audit_logs WHERE resource_type='channel'`, "%secret-token%").Scan(&total, &leaked); err != nil {
		t.Fatal(err)
	}
	if total == 0 || leaked != 0 {
		t.Fatalf("channel audit rows=%d leaked secrets=%d", total, leaked)
	}
}

func TestInvalidCreateRollsBackAndArchiveDisablesTargets(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.service.Create(ctx, telegramInput("invalid", "", "chat"), f.actor); err == nil {
		t.Fatal("invalid channel was created")
	}
	assertCount(t, f.db.Read, "channels", 0)
	assertCount(t, f.db.Read, "channel_secrets", 0)
	assertCount(t, f.db.Read, "audit_logs", 0)

	item, err := f.service.Create(ctx, channels.CreateInput{Name: "fake target", ProviderType: "fake", Config: map[string]any{"mode": "success"}}, f.actor)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	if _, err := f.db.Write.ExecContext(ctx, `INSERT INTO routing_rules(id,name,match_json,created_at_ms,updated_at_ms) VALUES('rule-1','rule','{}',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Write.ExecContext(ctx, `INSERT INTO routing_rule_targets(id,rule_id,channel_id,created_at_ms,updated_at_ms) VALUES('target-1','rule-1',?,?,?)`, item.ID, now, now); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Enable(ctx, item.ID, f.actor); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Archive(ctx, item.ID, f.actor); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Enable(ctx, item.ID, f.actor); !errors.Is(err, channels.ErrArchived) {
		t.Fatalf("enable archived error = %v", err)
	}
	var enabled int
	if err := f.db.Read.QueryRowContext(ctx, `SELECT enabled FROM routing_rule_targets WHERE id='target-1'`).Scan(&enabled); err != nil || enabled != 0 {
		t.Fatalf("target enabled=%d err=%v", enabled, err)
	}
	if _, err := f.service.Test(ctx, item.ID, f.actor); !errors.Is(err, channels.ErrArchived) {
		t.Fatalf("test archived error = %v", err)
	}
}

type sendSpy struct{ calls atomic.Int32 }

func (p *sendSpy) Type() string { return "send_spy" }
func (p *sendSpy) Definition() providers.ProviderDefinition {
	return providers.ProviderDefinition{Type: p.Type(), DisplayName: "Send spy", Description: "test", SchemaVersion: 1, Form: providers.FormSchema{Version: 1, Sections: []providers.FormSection{{Key: "behavior", Title: "Behavior", Fields: []providers.FormField{{Key: "mode", Label: "Mode", Type: "text", Required: true}}}}}, DefaultRateLimit: providers.RateLimitConfig{RatePerSecond: 1, Burst: 1, MaxConcurrency: 1}, DefaultTimeoutMS: 1000, DefaultMaxAttempts: 3, SupportedFormats: []string{"text"}}
}
func (p *sendSpy) DecodeConfig(value []byte, _ map[string]string) (any, error) {
	var result map[string]any
	err := json.Unmarshal(value, &result)
	return result, err
}
func (p *sendSpy) ValidateConfig(_ context.Context, value any) error {
	return providers.ValidateConfig(p.Definition().Form, value.(map[string]any))
}
func (p *sendSpy) MigrateConfig(_ context.Context, version int, value []byte) ([]byte, int, error) {
	return value, version, nil
}
func (p *sendSpy) Render(_ context.Context, _ providers.RenderInput, _ providers.CompiledTemplate) (providers.RenderedPayload, error) {
	return providers.RenderedPayload{}, nil
}
func (p *sendSpy) Send(_ context.Context, _ any, _ providers.RenderedPayload) providers.SendResult {
	p.calls.Add(1)
	return providers.SendResult{Success: true}
}

func TestTestEntryIsPendingAndDoesNotCallProvider(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager, _ := secrets.NewManager([]byte("0123456789abcdef0123456789abcdef"))
	registry := providers.NewRegistry()
	spy := &sendSpy{}
	if err := registry.Register(spy); err != nil {
		t.Fatal(err)
	}
	service := channels.NewService(storage.ChannelStore{DB: db}, registry, manager, clock.Fixed{Time: time.Date(2026, 8, 1, 7, 0, 0, 0, time.UTC)}, &sequenceIDs{})
	actor := channels.Actor{ID: "admin", RequestID: "test-request"}
	item, err := service.Create(ctx, channels.CreateInput{Name: "testable", ProviderType: "send_spy", Config: map[string]any{"mode": "success"}}, actor)
	if err != nil {
		t.Fatal(err)
	}
	deliveryID, err := service.Test(ctx, item.ID, actor)
	if err != nil {
		t.Fatal(err)
	}
	if spy.calls.Load() != 0 {
		t.Fatalf("Send called %d times", spy.calls.Load())
	}
	var status, kind, payload string
	if err := db.Read.QueryRowContext(ctx, `SELECT status,kind,rendered_payload_json FROM deliveries WHERE id=?`, deliveryID).Scan(&status, &kind, &payload); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || kind != "test" || strings.Contains(strings.ToLower(payload), "secret") {
		t.Fatalf("delivery = %s %s %s", status, kind, payload)
	}
	assertCount(t, db.Read, "messages", 1)
	assertCount(t, db.Read, "delivery_attempts", 0)
}

func TestDisableCancelsOrRetainsPendingNormalDeliveries(t *testing.T) {
	for _, policy := range []string{"cancel", "retain"} {
		t.Run(policy, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t)
			item, err := f.service.Create(ctx, telegramInput("alerts", "secret-token", "chat"), f.actor)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.service.Enable(ctx, item.ID, f.actor); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UnixMilli()
			if _, err := f.db.Write.Exec(`INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('disable-message','request','body','routed',?,?,?)`, now, now, now); err != nil {
				t.Fatal(err)
			}
			insert := func(id, kind, status string) {
				t.Helper()
				_, err := f.db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES(?,'disable-message',?,?,?,?,1,?,'{}','hash',3,?,?,?)`, id, item.ID, kind, item.Name, item.ProviderType, status, now, now, now)
				if err != nil {
					t.Fatal(err)
				}
			}
			// 仅有终态记录的通道仍可停用，预览应返回零计数。
			insert("history", "normal", "succeeded")
			if got, err := f.service.QueueSummary(ctx, item.ID); err != nil || got != (channels.QueueSummary{}) {
				t.Fatalf("history-only summary=%+v err=%v", got, err)
			}
			insert("pending", "normal", "pending")
			insert("retry", "normal", "retry")
			insert("processing", "normal", "processing")
			insert("test", "test", "pending")
			summary, err := f.service.QueueSummary(ctx, item.ID)
			if err != nil || summary.PendingRetryCount != 2 || summary.ProcessingCount != 1 || summary.TestPendingCount != 1 {
				t.Fatalf("summary=%+v err=%v", summary, err)
			}
			result, err := f.service.Disable(ctx, item.ID, policy, f.actor)
			if err != nil {
				t.Fatal(err)
			}
			wantStatus, wantCancelled, wantRetained := "cancelled", 2, 0
			if policy == "retain" {
				wantStatus, wantCancelled, wantRetained = "pending", 0, 2
			}
			var pendingStatus, retryStatus, processingStatus, testStatus string
			if err := f.db.Read.QueryRow(`SELECT
				(SELECT status FROM deliveries WHERE id='pending'),
				(SELECT status FROM deliveries WHERE id='retry'),
				(SELECT status FROM deliveries WHERE id='processing'),
				(SELECT status FROM deliveries WHERE id='test')`).Scan(&pendingStatus, &retryStatus, &processingStatus, &testStatus); err != nil {
				t.Fatal(err)
			}
			if pendingStatus != wantStatus || (policy == "cancel" && retryStatus != wantStatus) || (policy == "retain" && retryStatus != "retry") || processingStatus != "processing" || testStatus != "pending" {
				t.Fatalf("statuses=%s,%s,%s,%s", pendingStatus, retryStatus, processingStatus, testStatus)
			}
			if result.CancelledCount != wantCancelled || result.RetainedCount != wantRetained || result.ProcessingCount != 1 {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

func assertCount(t *testing.T, db *sql.DB, table string, want int) {
	t.Helper()
	var got int
	if err := db.QueryRowContext(context.Background(), `SELECT count(*) FROM `+table).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%s count = %d, want %d", table, got, want)
	}
}

func TestShortIDOwnershipAndExistingChannel(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	old, err := f.service.Create(ctx, telegramInput("运维群", "secret", "chat"), f.actor)
	if err != nil {
		t.Fatal(err)
	}
	input := telegramInput("备用群", "other-secret", "chat-2")
	input.ShortID = "backup"
	other, err := f.service.Create(ctx, input, f.actor)
	if err != nil {
		t.Fatal(err)
	}
	setID := func(id, short string, want error) {
		t.Helper()
		got, err := f.service.Update(ctx, id, channels.UpdateInput{ShortID: &short}, f.actor)
		if !errors.Is(err, want) || (err == nil && (got.ID != id || got.ShortID != short || got.ConfigVersion != 1)) {
			t.Fatalf("set %q to %q: got %+v, err=%v want=%v", id, short, got, err, want)
		}
	}
	for _, invalid := range []string{"运维群", "a b", "a/b", strings.Repeat("x", 65)} {
		setID(old.ID, invalid, channels.ErrShortIDInvalid)
	}
	setID(old.ID, other.ID, channels.ErrShortIDTaken)
	setID(old.ID, "Ops_1", nil)
	setID(old.ID, "ops-2", nil)
	setID(other.ID, "Ops_1", channels.ErrShortIDTaken)
	if got, err := f.service.Get(ctx, other.ID); err != nil || got.ShortID != "backup" {
		t.Fatalf("conflict did not roll back: %+v err=%v", got, err)
	}
	setID(old.ID, "", nil)
	setID(other.ID, "ops-2", channels.ErrShortIDTaken)
	setID(old.ID, "Ops_1", nil)
	clone, err := f.service.Clone(ctx, old.ID, f.actor)
	if err != nil || clone.ShortID != "" || clone.ID == old.ID {
		t.Fatalf("clone=%+v err=%v", clone, err)
	}
	if err := f.service.Archive(ctx, old.ID, f.actor); err != nil {
		t.Fatal(err)
	}
	setID(other.ID, "Ops_1", channels.ErrShortIDTaken)
}

func TestNotificationConfigRejectsInvalidEndpointsAndCredentials(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		provider string
		config   map[string]any
	}{
		{"serverchan", map[string]any{"send_key": "scx-bad-key"}},
		{"wxpusher", map[string]any{}},
		{"wxpusher", map[string]any{"spt": "AT_wrong-type"}},
		{"wxpusher", map[string]any{"spt": "SPT_one,SPT_two"}},
		{"gotify", map[string]any{"server_url": "https://push.example.com?token=private", "app_token": "token"}},
		{"bark", map[string]any{"server_url": "https://user:pass@push.example.com", "device_key": "key"}},
		{"ntfy", map[string]any{"topic": "test", "priority": 2.5}},
		{"ntfy", map[string]any{"topic": "test", "access_token": "token\r\nInvalid: value"}},
		{"pushover", map[string]any{"app_token": "token", "user_key": "key", "priority": 2}},
		{"slack_webhook", map[string]any{"webhook_url": "http://example.com/private"}},
		{"google_chat_webhook", map[string]any{"webhook_url": "https://example.com/private?key=value"}},
	} {
		if _, err := f.service.Create(t.Context(), channels.CreateInput{Name: tc.provider, ProviderType: tc.provider, Config: tc.config}, f.actor); err == nil {
			t.Errorf("%s accepted invalid configuration", tc.provider)
		}
	}
	assertCount(t, f.db.Read, "channels", 0)
}
