package sqlite

import (
	"errors"
	"testing"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/routing"
)

func newRouteSet(t *testing.T) (*Database, *routing.Service) {
	t.Helper()
	db := openTestDatabase(t)
	_, err := db.Write.Exec(`INSERT INTO channels(id,name,provider_type,enabled,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('on','on','fake',1,1,1,1,1),('off','off','fake',0,1,1,1,1);
 INSERT INTO message_templates(id,name,provider_type,format,body_template,created_at_ms,updated_at_ms) VALUES('tpl','test','fake','text','body',1,1);`)
	if err != nil {
		t.Fatal(err)
	}
	store := RouteStore{DB: db}
	return db, routing.NewService(store, routing.NewRegistry(store), clock.System{}, ids.NewULIDGenerator())
}
func TestRouteSetPreviewAndPublish(t *testing.T) {
	db, svc := newRouteSet(t)
	ctx := t.Context()
	target := routing.Target{ChannelID: "on", TemplateID: "tpl", Enabled: true, DeliveryMode: "immediate"}
	paused := target
	paused.ChannelID = "off"
	draft := routing.Set{Version: routing.SetVersion([]routing.Rule{}), Items: []routing.Rule{
		{Name: "one", Priority: 10, Enabled: true, Targets: []routing.Target{target, paused}},
		{Name: "two", Priority: 20, Enabled: true, StopOnMatch: true, Targets: []routing.Target{target}},
		{Name: "three", Priority: 30, Enabled: true},
		{Name: "four", Priority: 40},
	}}
	preview, err := svc.PreviewSet(ctx, draft, routing.Message{})
	if err != nil {
		t.Fatal(err)
	}
	steps := preview.Draft.Rules
	if len(preview.Current.Rules) != 0 || len(preview.Draft.Targets) != 1 || steps[0].Targets[1].Status != "channel_disabled" || steps[1].Targets[0].FirstRule != 1 || !steps[1].Stop || steps[2].StoppedBy != 2 || steps[3].Status != "disabled" {
		t.Fatalf("preview = %+v", preview)
	}
	if items, err := svc.List(ctx); err != nil || len(items) != 0 || svc.Revision() != 0 {
		t.Fatal("preview changed live configuration")
	}
	saved, err := svc.ApplySet(ctx, draft, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if got := svc.Test(routing.Message{}); len(got.Targets) != 1 || len(got.MatchedIDs) != 2 || svc.Revision() != 1 {
		t.Fatalf("live result: %+v", got)
	}
	if !saved[0].Targets[1].Enabled {
		t.Fatal("lost configured enable flag")
	}
	originalID := saved[0].Targets[0].ID
	changed := routing.Set{Version: routing.SetVersion(saved), Items: saved}
	saved[0].Name = "renamed"
	saved[1].Targets[0].DeliveryPriority = 42
	again, err := svc.ApplySet(ctx, changed, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if again[0].Targets[0].ID != originalID || again[1].Targets[0].ID == saved[1].Targets[0].ID {
		t.Fatal("wrong target identity after edit")
	}
	if _, err := svc.ApplySet(ctx, changed, routing.Actor{}); !errors.Is(err, routing.ErrSetConflict) {
		t.Fatalf("stale set: %v", err)
	}
	var count int
	if err := db.Read.QueryRow("SELECT count(*) FROM audit_logs WHERE action='route.apply'").Scan(&count); err != nil || count != 2 {
		t.Fatalf("audit count %d: %v", count, err)
	}
}

func TestRouteSetRollbackAndOwnership(t *testing.T) {
	db, svc := newRouteSet(t)
	ctx := t.Context()
	saved, err := svc.ApplySet(ctx, routing.Set{Version: routing.SetVersion([]routing.Rule{}), Items: []routing.Rule{
		{Name: "first", Priority: 1, Enabled: true},
		{Name: "second", Priority: 2, Enabled: true, Targets: []routing.Target{{ChannelID: "on", TemplateID: "tpl", DeliveryMode: "digest", Enabled: true, AggregateWindowMS: 60000}}},
	}}, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	version := routing.SetVersion(saved)
	if _, err := db.Write.Exec(`INSERT INTO digest_buckets(id,route_target_id,channel_id,template_id,aggregation_key,window_start_ms,window_end_ms,status,max_items,created_at_ms,updated_at_ms)
 VALUES('bucket',?,'on','tpl','group',1,2,'open',10,1,1)`, saved[1].Targets[0].ID); err != nil {
		t.Fatal(err)
	}
	empty := routing.Set{Version: version, Items: []routing.Rule{}}
	if _, err := svc.ApplySet(ctx, empty, routing.Actor{}); !errors.Is(err, routing.ErrInvalid) {
		t.Fatalf("missing deletion IDs: %v", err)
	}
	empty.DeletedIDs = []string{saved[0].ID, saved[1].ID}
	if _, err := svc.ApplySet(ctx, empty, routing.Actor{}); !errors.Is(err, routing.ErrInUse) {
		t.Fatalf("digest history: %v", err)
	}
	saved[0].Targets = saved[1].Targets
	if _, err := svc.ApplySet(ctx, routing.Set{Version: version, Items: saved}, routing.Actor{}); !errors.Is(err, routing.ErrInvalid) {
		t.Fatalf("foreign target: %v", err)
	}
	current, err := svc.List(ctx)
	if err != nil || routing.SetVersion(current) != version || svc.Revision() != 1 {
		t.Fatal("partial change escaped rollback")
	}
	current[1].Targets[0].AggregateWindowMS = 30000
	if _, err = svc.ApplySet(ctx, routing.Set{Version: version, Items: current}, routing.Actor{}); err != nil {
		t.Fatal(err)
	}
	var enabled bool
	if err = db.Read.QueryRow("SELECT enabled FROM routing_rule_targets WHERE id=?", saved[1].Targets[0].ID).Scan(&enabled); err != nil || enabled {
		t.Fatalf("old digest target: %t %v", enabled, err)
	}
}

func TestRouteSetConcurrentWriters(t *testing.T) {
	_, svc := newRouteSet(t)
	ctx := t.Context()
	results := make(chan error, 2)
	for _, name := range []string{"a", "b"} {
		go func() {
			_, err := svc.ApplySet(ctx, routing.Set{Version: routing.SetVersion([]routing.Rule{}), Items: []routing.Rule{{Name: name, Enabled: true}}}, routing.Actor{})
			results <- err
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, routing.ErrSetConflict) || svc.Revision() != 1 {
		t.Fatalf("concurrent writes: %v %v", first, second)
	}
}

func TestRouteSetPreviewMatchesSavedTargetOrder(t *testing.T) {
	_, svc := newRouteSet(t)
	ctx := t.Context()
	// 同一通道与模板只保留最早创建的目标。修改它的配置会产生新 ID，
	// 原先排第二的目标将优先命中，试算结果仍要对应画布原来的位置。
	first := routing.Target{ChannelID: "on", TemplateID: "tpl", DeliveryMode: "immediate", Enabled: true}
	second := first
	second.DeliveryPriority = 10
	items, err := svc.ApplySet(ctx, routing.Set{Version: routing.SetVersion([]routing.Rule{}), Items: []routing.Rule{
		{Name: "rule", Enabled: true, Targets: []routing.Target{first, second}},
	}}, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	draft := routing.Set{Version: routing.SetVersion(items), Items: items}
	draft.Items[0].Targets[0].DeliveryPriority = 20
	preview, err := svc.PreviewSet(ctx, draft, routing.Message{})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Current.Targets[0].DeliveryPriority != 0 || preview.Draft.Targets[0].DeliveryPriority != 10 || preview.Draft.Rules[0].Targets[0].Status != "duplicate" || preview.Draft.Rules[0].Targets[1].Status != "selected" {
		t.Fatalf("wrong target order: %+v", preview)
	}
	if _, err = svc.ApplySet(ctx, draft, routing.Actor{}); err != nil {
		t.Fatal(err)
	}
	if live := svc.Test(routing.Message{}); len(live.Targets) != 1 || live.Targets[0].ID != preview.Draft.Targets[0].ID {
		t.Fatalf("preview mismatch: %+v", live)
	}
}

func TestRouteSetEnabledLimitAndReorder(t *testing.T) {
	_, svc := newRouteSet(t)
	ctx := t.Context()
	draft := routing.Set{Version: routing.SetVersion([]routing.Rule{}), Items: make([]routing.Rule, routing.MaxEnabledRules+1)}
	for i := range draft.Items {
		draft.Items[i] = routing.Rule{Name: "rule", Priority: i + 1, Enabled: true}
	}
	var issue *routing.RuleError
	if _, err := svc.ApplySet(ctx, draft, routing.Actor{}); !errors.As(err, &issue) || issue.Index != routing.MaxEnabledRules {
		t.Fatalf("limit error: %v", err)
	}
	draft.Items[0].Enabled = false
	saved, err := svc.ApplySet(ctx, draft, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	version := routing.SetVersion(saved)
	last := len(saved) - 1
	saved[1], saved[last] = saved[last], saved[1]
	saved[1].Priority, saved[last].Priority = 2, last+1
	_, err = svc.ApplySet(ctx, routing.Set{Version: version, Items: saved}, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	live := svc.Test(routing.Message{})
	if len(live.MatchedIDs) != routing.MaxEnabledRules || live.MatchedIDs[0] != saved[1].ID {
		t.Fatalf("reorder not active: %v", live.MatchedIDs)
	}
}
