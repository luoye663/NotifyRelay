package sqlite

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/management"
	"github.com/yourname/notifyrelay/internal/operations"
)

func TestManagementMessagesCursorFTSAndCancel(t *testing.T) {
	db := openTestDatabase(t)
	ctx := context.Background()
	for _, item := range []struct{ id, title, content, status string }{{"m3", "alpha", "same", "routed"}, {"m2", "alpha special", "same", "routed"}, {"m1", "other", "same", "aggregated"}} {
		_, err := db.Write.ExecContext(ctx, `INSERT INTO messages(id,request_id,title,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,1000,1000,1000)`, item.id, "request-"+item.id, item.title, item.content, item.status)
		if err != nil {
			t.Fatal(err)
		}
	}
	store := ManagementStore{DB: db}
	first, err := store.Messages(ctx, management.ListOptions{Limit: 1})
	if err != nil || len(first.Items) != 1 || first.Items[0].ID != "m3" || first.NextCursor == "" {
		t.Fatalf("first page = %#v, %v", first, err)
	}
	cursor, _ := management.DecodeCursor(first.NextCursor)
	second, err := store.Messages(ctx, management.ListOptions{Limit: 2, Cursor: cursor})
	if err != nil || len(second.Items) != 2 || second.Items[0].ID != "m2" || second.Items[1].ID != "m1" {
		t.Fatalf("second page = %#v, %v", second, err)
	}
	searched, err := store.Messages(ctx, management.ListOptions{Limit: 10, Query: `alpha " * :`})
	if err != nil || len(searched.Items) != 2 {
		t.Fatalf("safe FTS = %#v, %v", searched, err)
	}
	if err := store.CancelMessage(ctx, "m3", management.Actor{ID: "admin"}, time.UnixMilli(2000)); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	var status string
	if err := db.Read.QueryRowContext(ctx, `SELECT status FROM messages WHERE id='m3'`).Scan(&status); err != nil || status != "cancelled" {
		t.Fatalf("status = %q, %v", status, err)
	}
	if err := store.CancelMessage(ctx, "m1", management.Actor{}, time.Now()); !errors.Is(err, management.ErrConflict) {
		t.Fatalf("aggregated cancel = %v", err)
	}
	var audits int
	if err := db.Read.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE action='message.cancel'`).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("audits = %d, %v", audits, err)
	}
}

type managementDiskProbe struct{ snapshot operations.DiskSnapshot }

func (p managementDiskProbe) Probe(context.Context, string) operations.DiskSnapshot {
	return p.snapshot
}

func TestDashboardUsesSharedDatabaseSizeProtection(t *testing.T) {
	db := openTestDatabase(t)
	monitor := operations.NewDiskMonitor(db.Path, managementDiskProbe{snapshot: operations.DiskSnapshot{DatabaseBytes: 100, FreeBytes: 1000, TotalBytes: 1000}})
	monitor.Refresh(context.Background())
	store := ManagementStore{DB: db, Disk: monitor, Defaults: management.Settings{MaxDatabaseBytes: 100, MinFreeDiskBytes: 1, MinFreeDiskPercent: 1, Timezone: "UTC"}}
	result, err := store.Dashboard(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !result.StorageProtected || result.StorageProtectionReason != "database_size" {
		t.Fatalf("dashboard protection=%+v", result)
	}
}

func TestManagementSettingsStoresProxyURLInPlaintext(t *testing.T) {
	db := openTestDatabase(t)
	store := ManagementStore{DB: db, Defaults: management.Settings{Timezone: "Asia/Shanghai"}}
	updated, err := store.UpdateSettings(context.Background(), management.Settings{RetentionDays: 30, BacklogWarningThreshold: 1000, Timezone: "UTC", UseOutboundProxy: true, OutboundProxyURL: "http://proxy.invalid:8080"}, management.Actor{ID: "admin"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if updated.OutboundProxyURL != "http://proxy.invalid:8080" || !updated.OutboundProxyConfigured {
		t.Fatalf("settings response: %#v", updated)
	}
	loaded, err := store.Settings(context.Background())
	if err != nil || loaded.OutboundProxyURL != "http://proxy.invalid:8080" || !loaded.OutboundProxyConfigured {
		t.Fatalf("loaded settings: %#v, %v", loaded, err)
	}
	var raw string
	if err := db.Read.QueryRow(`SELECT value_json FROM app_settings WHERE key='system'`).Scan(&raw); err != nil || !strings.Contains(raw, "http://proxy.invalid:8080") || strings.Contains(raw, "proxy_ciphertext") {
		t.Fatalf("proxy URL was not stored in plaintext: %v, %s", err, raw)
	}
	runtime, err := store.RuntimeSettings(context.Background())
	if err != nil || runtime.OutboundProxyURL != "http://proxy.invalid:8080" || !runtime.UseOutboundProxy {
		t.Fatalf("runtime settings: %#v, %v", runtime, err)
	}
	cleared, err := store.UpdateSettings(context.Background(), management.Settings{RetentionDays: 30, BacklogWarningThreshold: 1000, Timezone: "UTC", UseOutboundProxy: false, OutboundProxyURL: "http://proxy.invalid:8080"}, management.Actor{ID: "admin"}, time.Now())
	if err != nil || cleared.OutboundProxyConfigured || cleared.OutboundProxyURL != "" {
		t.Fatalf("clear proxy: %#v, %v", cleared, err)
	}
}

func TestManagementSettingsTurnstileSecretLifecycleAndAuditRedaction(t *testing.T) {
	db := openTestDatabase(t)
	store := ManagementStore{DB: db, Defaults: management.Settings{Timezone: "UTC"}}
	base := management.Settings{CompletedDays: 7, DeadDays: 30, AuditDays: 90, RuntimeSampleIntervalSeconds: 15, RuntimeHistoryRetentionHours: 168, MaxPendingDeliveries: 1000, MaxOpenDigestBuckets: 100, MaxDatabaseBytes: 5 << 30, MinFreeDiskBytes: 2 << 30, MinFreeDiskPercent: 10, Timezone: "UTC", TurnstileEnabled: true, TurnstileSiteKey: "site", TurnstileSecretKey: "super-secret"}
	updated, err := store.UpdateSettings(context.Background(), base, management.Actor{ID: "admin"}, time.Now())
	if err != nil || !updated.TurnstileSecretConfigured {
		t.Fatalf("initial update = %+v, %v", updated, err)
	}
	base.TurnstileSecretKey = ""
	kept, err := store.UpdateSettings(context.Background(), base, management.Actor{ID: "admin"}, time.Now())
	if err != nil || kept.TurnstileSecretKey != "super-secret" {
		t.Fatalf("kept secret = %+v, %v", kept, err)
	}
	base.TurnstileEnabled = false
	base.TurnstileClearSecret = true
	cleared, err := store.UpdateSettings(context.Background(), base, management.Actor{ID: "admin"}, time.Now())
	if err != nil || cleared.TurnstileSecretConfigured || cleared.TurnstileSecretKey != "" {
		t.Fatalf("cleared secret = %+v, %v", cleared, err)
	}
	var audit string
	if err := db.Read.QueryRow(`SELECT summary_json FROM audit_logs WHERE action='settings.update' ORDER BY created_at_ms LIMIT 1`).Scan(&audit); err != nil || strings.Contains(audit, "super-secret") {
		t.Fatalf("audit leaked secret: %v, %q", err, audit)
	}
}

func TestManagementSettingsReadsStage11JSON(t *testing.T) {
	db := openTestDatabase(t)
	_, err := db.Write.Exec(`INSERT INTO app_settings(key,value_json,updated_at_ms) VALUES('system','{"retention_days":14,"backlog_warning_threshold":1234,"timezone":"UTC","allow_private_webhook_targets":true}',1)`)
	if err != nil {
		t.Fatal(err)
	}
	value, err := (ManagementStore{DB: db}).Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if value.CompletedDays != 14 || value.MaxPendingDeliveries != 1234 || !value.AllowPrivateWebhook {
		t.Fatalf("compatibility settings=%+v", value)
	}
}

func TestDashboardCountsOnlyExternalIngest(t *testing.T) {
	db := openTestDatabase(t)
	ctx := context.Background()
	now := time.UnixMilli(1_800_000_000_000)
	if _, err := db.Write.ExecContext(ctx, `INSERT INTO api_tokens(id,name,token_prefix,token_hash,created_at_ms,updated_at_ms) VALUES('token','test','prefix',x'01',?,?)`, now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	items := []struct {
		id      string
		token   any
		created time.Time
	}{{"external-recent", "token", now.Add(-30 * time.Minute)}, {"external-day", "token", now.Add(-2 * time.Hour)}, {"channel-test", nil, now.Add(-10 * time.Minute)}, {"system-digest", nil, now.Add(-5 * time.Minute)}}
	for _, item := range items {
		if _, err := db.Write.ExecContext(ctx, `INSERT INTO messages(id,api_token_id,request_id,source,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,'test','body','routed',?,?,?)`, item.id, item.token, "request-"+item.id, item.created.UnixMilli(), item.created.UnixMilli(), item.created.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	dashboard, err := (ManagementStore{DB: db}).Dashboard(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Ingest["1h"] != 1 || dashboard.Ingest["24h"] != 2 {
		t.Fatalf("ingest = %#v", dashboard.Ingest)
	}
}
