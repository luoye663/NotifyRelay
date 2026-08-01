package sqlite

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/management"
	"github.com/yourname/notifyrelay/internal/secrets"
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

func TestManagementSettingsNeverReturnProxyURL(t *testing.T) {
	db := openTestDatabase(t)
	manager, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	store := ManagementStore{DB: db, Secrets: manager, Defaults: management.Settings{Timezone: "Asia/Shanghai"}}
	updated, err := store.UpdateSettings(context.Background(), management.Settings{RetentionDays: 30, BacklogWarningThreshold: 1000, Timezone: "UTC", OutboundProxyURL: "https://proxy.invalid"}, management.Actor{ID: "admin"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if updated.OutboundProxyURL != "" || !updated.OutboundProxyConfigured {
		t.Fatalf("unsafe settings response: %#v", updated)
	}
	loaded, err := store.Settings(context.Background())
	if err != nil || loaded.OutboundProxyURL != "" || !loaded.OutboundProxyConfigured {
		t.Fatalf("loaded settings: %#v, %v", loaded, err)
	}
	var raw string
	if err := db.Read.QueryRow(`SELECT value_json FROM app_settings WHERE key='system'`).Scan(&raw); err != nil || strings.Contains(raw, "proxy.invalid") {
		t.Fatalf("proxy URL leaked in settings: %v, %s", err, raw)
	}
	cleared, err := store.UpdateSettings(context.Background(), management.Settings{RetentionDays: 30, BacklogWarningThreshold: 1000, Timezone: "UTC", ClearOutboundProxy: true}, management.Actor{ID: "admin"}, time.Now())
	if err != nil || cleared.OutboundProxyConfigured {
		t.Fatalf("clear proxy: %#v, %v", cleared, err)
	}
}
