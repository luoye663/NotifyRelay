package templates_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

type sequence struct {
	mu   sync.Mutex
	next int
}

func (g *sequence) New() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.next++
	return fmt.Sprintf("id-%03d", g.next), nil
}

func testService(t *testing.T) (*templates.Service, *storage.Database) {
	t.Helper()
	db, err := storage.OpenWith(t.Context(), t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	service := templates.NewService(storage.TemplateStore{DB: db}, builtin.MustRegistry(), templates.NewEngine(time.UTC), clock.Fixed{Time: time.Date(2026, 8, 1, 1, 2, 3, 0, time.UTC)}, &sequence{})
	return service, db
}

func TestSeedCloneVersionAndArchive(t *testing.T) {
	ctx := context.Background()
	service, db := testService(t)
	if err := service.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.ExecContext(ctx, `UPDATE message_templates SET version=1,body_template='legacy digest' WHERE id='builtin.digest.summary'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.ExecContext(ctx, `UPDATE message_templates SET version=1,body_template='legacy telegram' WHERE id='builtin.telegram.markdown-v2'`); err != nil {
		t.Fatal(err)
	}
	if err := service.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.Read.QueryRowContext(ctx, `SELECT count(*) FROM message_templates WHERE is_builtin=1`).Scan(&count); err != nil || count != 25 {
		t.Fatalf("built-ins=%d err=%v", count, err)
	}
	var digestVersion int
	var digestBody string
	if err := db.Read.QueryRowContext(ctx, `SELECT version,body_template FROM message_templates WHERE id='builtin.digest.summary'`).Scan(&digestVersion, &digestBody); err != nil || digestVersion != 2 || !strings.Contains(digestBody, "Window:") {
		t.Fatalf("digest default version=%d body=%q err=%v", digestVersion, digestBody, err)
	}
	var telegramVersion int
	var telegramBody string
	if err := db.Read.QueryRowContext(ctx, `SELECT version,body_template FROM message_templates WHERE id='builtin.telegram.markdown-v2'`).Scan(&telegramVersion, &telegramBody); err != nil || telegramVersion != 2 || strings.Contains(telegramBody, `\n`) || !strings.Contains(telegramBody, "\n") {
		t.Fatalf("telegram default version=%d body=%q err=%v", telegramVersion, telegramBody, err)
	}
	// 原版本的内置模板名来自旧数据库，用户克隆后自行修改的名称和正文应原样保存。
	if _, err := db.Write.ExecContext(ctx, `UPDATE message_templates SET name='旧版模板' WHERE id='builtin.generic.json'`); err != nil {
		t.Fatal(err)
	}
	clone, err := service.Clone(ctx, "builtin.generic.json", templates.Actor{ID: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if clone.IsBuiltin || clone.Version != 1 || clone.Name != "Generic JSON copy" {
		t.Fatalf("clone=%+v", clone)
	}
	input := templates.Input{Name: clone.Name, ProviderType: clone.ProviderType, Draft: templates.Draft{Format: clone.Format, BodyTemplate: clone.BodyTemplate, ExtraTemplateFields: clone.ExtraTemplateFields}}
	unchanged, err := service.Update(ctx, clone.ID, input, templates.Actor{ID: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Version != 1 {
		t.Fatalf("no-op version=%d", unchanged.Version)
	}
	input.Name = "自定义模板"
	input.Draft.BodyTemplate = `{"changed":true}`
	updated, err := service.Update(ctx, clone.ID, input, templates.Actor{ID: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != 2 || updated.Name != input.Name || updated.BodyTemplate != input.Draft.BodyTemplate {
		t.Fatalf("updated version=%d", updated.Version)
	}
	if err := service.Archive(ctx, clone.ID, templates.Actor{ID: "admin"}); err != nil {
		t.Fatal(err)
	}
	archived, err := service.Get(ctx, clone.ID)
	if err != nil || archived.ArchivedAt == nil {
		t.Fatalf("archived=%+v err=%v", archived, err)
	}
	if err := service.Archive(ctx, "builtin.generic.json", templates.Actor{}); err == nil {
		t.Fatal("built-in template was archived")
	}
	if err := service.Delete(ctx, "builtin.generic.json", templates.Actor{}); err == nil {
		t.Fatal("built-in template was deleted")
	}
	if err := service.Delete(ctx, clone.ID, templates.Actor{ID: "admin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(ctx, clone.ID); !errors.Is(err, templates.ErrNotFound) {
		t.Fatalf("deleted template error=%v", err)
	}
}

func TestProviderPreviewContracts(t *testing.T) {
	ctx := context.Background()
	service, _ := testService(t)
	message := templates.SampleMessage()
	generic, err := service.Preview(ctx, "generic_webhook", templates.Draft{Format: "json", BodyTemplate: `{"server":{{ json (metadata "server.name") }}}`}, message)
	if err != nil {
		t.Fatal(err)
	}
	if generic.ByteLength == 0 || !strings.Contains(fmt.Sprint(generic.Payload), "api-01") {
		t.Fatalf("generic=%+v", generic)
	}
	fake, err := service.Preview(ctx, "fake", templates.Draft{Format: "text", BodyTemplate: `{{ .Content }}`}, message)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fmt.Sprint(fake.Payload), message.Content) {
		t.Fatalf("fake=%+v", fake)
	}
	telegram, err := service.Preview(ctx, "telegram", templates.Draft{Format: "html", BodyTemplate: `{{ .Content }}`}, message)
	if err != nil || !strings.Contains(fmt.Sprint(telegram.Payload), message.Content) {
		t.Fatalf("telegram=%+v error=%v", telegram, err)
	}
	if _, err := service.Preview(ctx, "generic_webhook", templates.Draft{Format: "json", BodyTemplate: `{"broken":`}, message); err == nil {
		t.Fatal("invalid JSON preview succeeded")
	}
	if _, err := service.Preview(ctx, "fake", templates.Draft{Format: "text", BodyTemplate: strings.Repeat("x", 70<<10)}, message); err == nil || !strings.Contains(err.Error(), "provider limit") {
		t.Fatalf("oversize error=%v", err)
	}
	// 正文恰好 65535 字节，封装成 JSON 后会超过默认的 64 KiB 预览限制。
	message.Content = strings.Repeat("通", 21845)
	wx, err := service.Preview(ctx, "wxpusher", templates.Draft{Format: "text", BodyTemplate: `{{ .Content }}`}, message)
	if err != nil || wx.Payload.(map[string]any)["content"] != message.Content {
		t.Fatalf("WxPusher preview rejected or truncated valid content: %v", err)
	}
}

func TestNativeClickActions(t *testing.T) {
	service, _ := testService(t)
	message := templates.SampleMessage()
	for _, tc := range []struct {
		action, target string
		kind           pb.Action_Kind
		want           string
	}{
		{"detail", "", pb.Action_DETAIL, ""},
		{"url", "{{ .URL }}", pb.Action_URL, message.URL},
		{"url", "https://example.org/events", pb.Action_URL, "https://example.org/events"},
		{"app", "com.example.alerts", pb.Action_APP, "com.example.alerts"},
	} {
		draft := templates.Draft{Format: "markdown", TitleTemplate: "{{ .Title }}", BodyTemplate: "{{ .Content }}", ExtraTemplateFields: map[string]string{"action": tc.action, "target": tc.target}}
		result, err := service.Preview(t.Context(), "notifyrelay", draft, message)
		if err != nil {
			t.Fatal(err)
		}
		p := result.Payload.(*pb.Push)
		if p.Action.Kind != tc.kind || p.Action.Target != tc.want || p.Level != pb.Level_WARNING || p.Format != pb.Format_MARKDOWN || p.Title != message.Title || p.Source != message.Source || len(p.Tags) != len(message.Tags) {
			t.Fatalf("unexpected preview: %v", p)
		}
		if tc.target == "{{ .URL }}" {
			missing := message
			missing.URL = ""
			result, err = service.Preview(t.Context(), "notifyrelay", draft, missing)
			if err != nil || result.Payload.(*pb.Push).Action.Kind != pb.Action_DETAIL {
				t.Fatalf("missing URL: %v", err)
			}
		}
	}
	for _, fields := range []map[string]string{
		{"action": "app", "target": "{{ .Source }}"},
		{"action": "app", "target": "com.example/.MainActivity"},
		{"action": "url", "target": "https://user:pass@example.org"},
		{"action": "url", "target": "intent://example.org"},
		{"action": "url", "target": "https://example.org/{{ .Content }}"},
		{"action": "{{ .Level }}"},
	} {
		input := templates.Input{Name: "invalid action", ProviderType: "notifyrelay", Draft: templates.Draft{Format: "text", BodyTemplate: "body", ExtraTemplateFields: fields}}
		if _, err := service.Create(t.Context(), input, templates.Actor{}); !errors.Is(err, templates.ErrRender) {
			t.Fatalf("accepted action %v: %v", fields, err)
		}
	}
}

func TestSlackPreviewUsesPlatformCharactersAndFormats(t *testing.T) {
	service, _ := testService(t)
	draft := templates.Draft{Format: "markdown", BodyTemplate: "{{ .Content }}"}
	message := templates.TemplateMessage{Content: strings.Repeat("告", 30000)}
	preview, err := service.Preview(t.Context(), "slack_webhook", draft, message)
	if err != nil || preview.Payload.(map[string]any)["text"] != message.Content {
		t.Fatalf("valid non-ASCII preview rejected or truncated: %v", err)
	}
	draft.Format = "markdown_v2"
	if _, err = service.Preview(t.Context(), "slack_webhook", draft, message); err == nil {
		t.Fatal("Slack accepted Telegram MarkdownV2")
	}
}
