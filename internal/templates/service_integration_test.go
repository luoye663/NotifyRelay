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
	"github.com/luoye663/NotifyRelay/internal/storage/sqlite"
	"github.com/luoye663/NotifyRelay/internal/templates"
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

func testService(t *testing.T) (*templates.Service, *sqlite.Database) {
	t.Helper()
	db, err := sqlite.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	service := templates.NewService(sqlite.TemplateStore{DB: db}, builtin.MustRegistry(), templates.NewEngine(time.UTC), clock.Fixed{Time: time.Date(2026, 8, 1, 1, 2, 3, 0, time.UTC)}, &sequence{})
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
	if err := db.Read.QueryRowContext(ctx, `SELECT count(*) FROM message_templates WHERE is_builtin=1`).Scan(&count); err != nil || count != 11 {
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
	clone, err := service.Clone(ctx, "builtin.generic.json", templates.Actor{ID: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if clone.IsBuiltin || clone.Version != 1 {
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
	input.Draft.BodyTemplate = `{"changed":true}`
	updated, err := service.Update(ctx, clone.ID, input, templates.Actor{ID: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != 2 {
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
}
