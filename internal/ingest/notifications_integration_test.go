package ingest_test

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/digest"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

func TestNotificationChannelsFromSetupToDelivery(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	seedIngestFixtures(t, db, now)
	registry := builtin.MustRegistry()
	generator := ids.NewULIDGenerator()
	engine := templates.NewEngine(time.UTC)
	fixed := clock.Fixed{Time: now}
	tpl := templates.NewService(storage.TemplateStore{DB: db}, registry, engine, fixed, generator)
	if err := tpl.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	manager, _ := secrets.NewManager(make([]byte, 32))
	service := channels.NewService(storage.ChannelStore{DB: db}, registry, manager, fixed, generator)
	actor := channels.Actor{ID: "admin"}
	const hook = "https://example.org/private-hook"
	inputs := map[string]map[string]any{
		"serverchan":          {"send_key": "SCTprivate-key"},
		"pushplus":            {"token": "private-token"},
		"wxpusher":            {"spt": "SPT_private-token"},
		"bark":                {"device_key": "private-device"},
		"pushdeer":            {"push_key": "private-key"},
		"ntfy":                {"topic": "ops", "access_token": "private-token"},
		"gotify":              {"server_url": "https://example.org/notify/", "app_token": "private-token"},
		"pushover":            {"app_token": "private-token", "user_key": "private-user"},
		"slack_webhook":       {"webhook_url": hook},
		"discord_webhook":     {"webhook_url": hook},
		"teams_workflow":      {"webhook_url": hook},
		"google_chat_webhook": {"webhook_url": hook + "?key=private-key&token=private-token"},
	}
	token := auth.APIToken{ID: "token", Scopes: []string{"messages:send", "messages:send:direct"}, RatePerSecond: 100, Burst: 100}
	var ntfyID string
	checkPayload := func(raw, title, body string) {
		t.Helper()
		if strings.Count(raw, title) != 1 || strings.Count(raw, body) != 1 || strings.Contains(raw, "private-") || strings.Contains(raw, `"stage":5`) {
			t.Fatalf("unexpected payload: %s", raw)
		}
	}
	for key, config := range inputs {
		item, err := service.Create(ctx, channels.CreateInput{ProviderType: key, Name: key, Config: config}, actor)
		if err != nil {
			t.Fatalf("create %s: %v", key, err)
		}
		if item.Enabled || item.RatePerSecond != 1 || item.Burst != 1 || item.MaxConcurrency != 1 || item.TimeoutMS != 15000 || item.MaxAttempts != 8 {
			t.Fatalf("invalid defaults for %s", key)
		}
		for k, v := range config {
			if strings.Contains(v.(string), "private-") {
				if !item.Secrets[k].IsSet || item.Secrets[k].Masked != "********" || item.Config[k] != nil {
					t.Fatalf("unmasked %s.%s", key, k)
				}
				config[k] = ""
			}
		}
		updated, err := service.Update(ctx, item.ID, channels.UpdateInput{Config: config}, actor)
		if err != nil || updated.ConfigVersion != item.ConfigVersion {
			t.Fatalf("retain %s: %v", key, err)
		}
		testID, err := service.Test(ctx, item.ID, actor)
		if err != nil {
			t.Fatalf("test %s: %v", key, err)
		}
		var raw string
		if err = db.Read.QueryRow("SELECT rendered_payload_json FROM deliveries WHERE id=?", testID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		checkPayload(raw, "NotifyRelay test", "Channel test delivery")
		if err = service.Enable(ctx, item.ID, actor); err != nil {
			t.Fatal(err)
		}
		token.AllowedChannelIDs = append(token.AllowedChannelIDs, item.ID)
		if key == "ntfy" {
			ntfyID = item.ID
		}
	}
	for _, item := range templates.DefaultTemplates(now) {
		if inputs[item.ProviderType] == nil {
			continue
		}
		preview, err := tpl.Preview(ctx, item.ProviderType, item.Draft, templates.TemplateMessage{Title: "标题", Content: "正文"})
		if err != nil {
			t.Fatalf("preview %s: %v", item.ProviderType, err)
		}
		raw, _ := json.Marshal(preview.Payload)
		checkPayload(string(raw), "标题", "正文")
	}
	if _, err = db.Write.Exec("UPDATE routing_rule_targets SET channel_id=?,template_id='builtin.ntfy.text'", ntfyID); err != nil {
		t.Fatal(err)
	}
	routes := routing.NewRegistry(storage.RouteStore{DB: db})
	if err = routes.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	writer := ingest.NewWriter(storage.IngestStore{DB: db}, routes, engine, registry, fixed, generator, 64)
	defer writer.Close(ctx)
	direct := submit(t, writer, token, []ingest.MessageInput{{Title: "直发", Content: "内容", ChannelIDs: token.AllowedChannelIDs}})
	if direct.Messages[0].DeliveryCount != len(inputs) {
		t.Fatalf("direct targets: %+v", direct)
	}
	rows, err := db.Read.Query("SELECT rendered_payload_json FROM deliveries WHERE message_id=?", direct.Messages[0].MessageID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var payload string
		if err = rows.Scan(&payload); err != nil {
			t.Fatal(err)
		}
		checkPayload(payload, "直发", "内容")
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	submit(t, writer, token, []ingest.MessageInput{{Title: "告警", Content: "即时内容", RouteKey: "immediate"}, {Title: "告警", Content: "汇总内容", RouteKey: "digest"}})
	flusher := digest.NewFlusher(storage.DigestStore{DB: db}, engine, registry, clock.Fixed{Time: now.Add(time.Minute)}, generator, slog.Default())
	if n, err := flusher.FlushOnce(ctx); err != nil || n != 1 {
		t.Fatalf("digest flush=%d %v", n, err)
	}
	var count int
	message := "rendered_payload_json ->> 'message'"
	if db.Postgres() {
		message = "rendered_payload_json::json ->> 'message'"
	}
	if err = db.Read.QueryRow(`SELECT count(*) FROM deliveries WHERE channel_id=? AND
        (`+message+`='即时内容' OR (kind='system' AND `+message+` LIKE '%汇总内容%'))`, ntfyID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("routed and digest deliveries=%d %v", count, err)
	}
}
