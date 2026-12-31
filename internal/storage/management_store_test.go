package storage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/domain"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/queue"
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

func TestManagementMessageDeliverySummaries(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "a", "original", "normal", true, 3, now)
	seedQueueDelivery(t, db, "b", "retrying", "normal", true, 3, now.Add(-time.Minute))
	seedAdditionalDelivery(t, db, "a", "other", "normal", 3, now.Add(-2*time.Minute), nil)
	_, err := db.Write.Exec(`
		UPDATE deliveries SET status='dead',attempt_count=3 WHERE id='original';
		UPDATE deliveries SET message_id='message-original',status='retry',attempt_count=2 WHERE id='retrying';
		UPDATE messages SET status='aggregated' WHERE id='message-retrying';
		INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,
			channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,
			created_at_ms,updated_at_ms,replay_of_delivery_id)
			VALUES('replay','message-original','a','a','fake',1,'succeeded','{}','hash',3,1,1,1,'original')`)
	if err != nil {
		t.Fatal(err)
	}
	store := ManagementStore{DB: db}
	first, err := store.Messages(t.Context(), management.ListOptions{Limit: 2})
	if err != nil || len(first.Items) != 2 || first.NextCursor == "" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	want := domain.DeliverySummary{Dead: 1, Retry: 1, Succeeded: 1}
	if got := first.Items[0].DeliverySummary; got == nil || *got != want {
		t.Fatalf("multi-channel and replay summary = %+v, want %+v", got, want)
	}
	if got := first.Items[1].DeliverySummary; got == nil || *got != (domain.DeliverySummary{}) {
		t.Fatalf("digest-only summary = %+v", got)
	}
	cursor, err := management.DecodeCursor(first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	next, err := store.Messages(t.Context(), management.ListOptions{Limit: 2, Cursor: cursor})
	if err != nil || len(next.Items) != 1 || next.Items[0].DeliverySummary == nil || *next.Items[0].DeliverySummary != (domain.DeliverySummary{Pending: 1}) {
		t.Fatalf("next page = %+v, %v", next, err)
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
	store := ManagementStore{DB: db, Defaults: management.Settings{MaxDatabaseBytes: 100, MinFreeDiskBytes: 1, MinFreeDiskPercent: 1, Timezone: "UTC"}}
	service := management.New(store, clock.System{})
	service.Disk = monitor
	result, err := service.Dashboard(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.StorageProtected || result.StorageProtectionReason != "database_size" {
		t.Fatalf("dashboard protection=%+v", result)
	}
	service.Disk = operations.NewDiskMonitor(db.Path, managementDiskProbe{snapshot: operations.DiskSnapshot{DatabaseBytes: 90, FreeBytes: 1000, TotalBytes: 1000}})
	service.Disk.Refresh(t.Context())
	next, err := service.Dashboard(t.Context())
	if err != nil || next.StorageProtected || next.DatabaseBytes != 90 || next.SampledAtMS != result.SampledAtMS {
		t.Fatalf("capacity while cached: %+v err=%v", next, err)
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

func TestManagementSettingsPersistSiteText(t *testing.T) {
	db := openTestDatabase(t)
	store := ManagementStore{DB: db}
	settings, err := store.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	settings.SiteTitle, settings.SiteDescription = "星云", "运维 & 告警"
	if _, err := store.UpdateSettings(t.Context(), settings, management.Actor{ID: "admin"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Settings(t.Context())
	if err != nil || loaded.SiteTitle != settings.SiteTitle || loaded.SiteDescription != settings.SiteDescription {
		t.Fatalf("stored site = %q, %q, %v", loaded.SiteTitle, loaded.SiteDescription, err)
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
	if _, err := db.Write.ExecContext(ctx, `INSERT INTO api_tokens(id,name,token_prefix,token_hash,created_at_ms,updated_at_ms) VALUES('token','test','prefix',?,?,?)`, []byte{1}, now.UnixMilli(), now.UnixMilli()); err != nil {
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

func TestTrendBucketsAndMessageAttempts(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	from := now.Add(-time.Hour + time.Millisecond)
	seedQueueDelivery(t, db, "channel", "first", "normal", true, 3, from)
	seedAdditionalDelivery(t, db, "channel", "last", "normal", 3, now, nil)
	seedAdditionalDelivery(t, db, "channel", "before", "normal", 3, from.Add(-time.Millisecond), nil)
	seedAdditionalDelivery(t, db, "channel", "after", "normal", 3, now.Add(time.Millisecond), nil)
	seedAdditionalDelivery(t, db, "channel", "test", "test", 3, now, nil)
	if _, err := db.Write.Exec(`INSERT INTO api_tokens(id,name,token_prefix,token_hash,created_at_ms,updated_at_ms) VALUES('token','test','prefix',?,1,1)`, []byte{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`
		UPDATE messages SET api_token_id='token' WHERE id<>'message-test';
		INSERT INTO messages(id,request_id,api_token_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
			SELECT 'unmatched','unmatched','token','body','no_route',scheduled_at_ms,created_at_ms,updated_at_ms FROM messages WHERE id='message-first';
		UPDATE deliveries SET status='succeeded' WHERE id='first';
		UPDATE deliveries SET status='dead',last_error_code='TIMEOUT' WHERE id='last';
		INSERT INTO delivery_attempts(id,delivery_id,attempt_no,lease_token,started_at_ms,duration_ms,outcome,http_status,created_at_ms) VALUES
			('a2','first',2,'lease2',2000,10,'success',200,2000),
			('a1','first',1,'lease1',1000,5,'retry',429,1000),
			('other','last',1,'lease3',3000,9,'permanent_failure',400,3000)`); err != nil {
		t.Fatal(err)
	}
	store := ManagementStore{DB: db}
	trends, err := store.Trends(t.Context(), now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if trends.FromMS != from.UnixMilli() || trends.ToMS != now.UnixMilli() || len(trends.Buckets) != 12 {
		t.Fatalf("window: %+v", trends)
	}
	first, last := trends.Buckets[0], trends.Buckets[11]
	if first.Ingest != 2 || first.NoRoute != 1 || first.Deliveries != 1 || first.Succeeded != 1 || last.Ingest != 1 || last.Deliveries != 2 || last.Dead != 1 {
		t.Fatalf("buckets: %+v", trends)
	}
	if trends.Buckets[1] != (management.TrendBucket{StartMS: from.Add(5 * time.Minute).UnixMilli()}) {
		t.Fatal("empty bucket not filled")
	}
	external, err := store.Messages(t.Context(), management.ListOptions{Origin: "external", FromMS: trends.FromMS, ToMS: trends.ToMS, Limit: 10})
	if err != nil || int64(len(external.Items)) != first.Ingest+last.Ingest {
		t.Fatalf("external messages = %+v, %v", external, err)
	}
	for _, tc := range []struct {
		status string
		want   int64
	}{
		{"succeeded_or_dead", first.Succeeded + last.Dead},
		{"backlog", 1},
	} {
		page, err := (QueueStore{DB: db}).List(t.Context(), queue.ListOptions{Status: tc.status, FromMS: trends.FromMS, ToMS: trends.ToMS, Limit: 10})
		if err != nil || int64(len(page.Items)) != tc.want {
			t.Fatalf("delivery filter %s = %+v, %v", tc.status, page, err)
		}
	}
	week, err := store.Trends(t.Context(), now, 7*24*time.Hour)
	if err != nil || len(week.Buckets) != 14 {
		t.Fatalf("weekly buckets: %+v %v", week, err)
	}
	dash, err := store.Dashboard(t.Context(), now)
	if err != nil || len(dash.RecentFailures) != 1 || dash.RecentFailures[0]["id"] != "last" {
		t.Fatalf("recent failures: %+v %v", dash.RecentFailures, err)
	}
	msg, err := store.Message(t.Context(), "message-first")
	if err != nil {
		t.Fatal(err)
	}
	attempts := msg.Attempts
	if len(attempts) != 2 || attempts[0]["http_status"] != int64(429) || attempts[1]["outcome"] != "success" {
		t.Fatalf("attempts: %+v", attempts)
	}
}
