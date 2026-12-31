package storage

import (
	"errors"
	"testing"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/routing"
)

func newRouteSet(t *testing.T) (*Database, *routing.Service) {
	t.Helper()
	return seedRouteSet(t, openTestDatabase(t))
}

func seedRouteSet(t *testing.T, db *Database) (*Database, *routing.Service) {
	t.Helper()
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
	draft := routing.Set{Version: routing.NewSet([]routing.Rule{}, nil).Version, Items: []routing.Rule{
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
	if !saved.Items[0].Targets[1].Enabled {
		t.Fatal("lost configured enable flag")
	}
	originalID := saved.Items[0].Targets[0].ID
	changed := saved
	saved.Items[0].Name = "renamed"
	saved.Items[1].Targets[0].DeliveryPriority = 42
	again, err := svc.ApplySet(ctx, changed, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if again.Items[0].Targets[0].ID != originalID || again.Items[1].Targets[0].ID == saved.Items[1].Targets[0].ID {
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
	saved, err := svc.ApplySet(ctx, routing.Set{Version: routing.NewSet([]routing.Rule{}, nil).Version, Items: []routing.Rule{
		{Name: "first", Priority: 1, Enabled: true},
		{Name: "second", Priority: 2, Enabled: true, Targets: []routing.Target{{ChannelID: "on", TemplateID: "tpl", DeliveryMode: "digest", Enabled: true, AggregateWindowMS: 60000}}},
	}}, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	version := saved.Version
	if _, err := db.Write.Exec(`INSERT INTO digest_buckets(id,route_target_id,channel_id,template_id,aggregation_key,window_start_ms,window_end_ms,status,max_items,created_at_ms,updated_at_ms)
 VALUES('bucket',?,'on','tpl','group',1,2,'open',10,1,1)`, saved.Items[1].Targets[0].ID); err != nil {
		t.Fatal(err)
	}
	empty := routing.Set{Version: version, Items: []routing.Rule{}}
	if _, err := svc.ApplySet(ctx, empty, routing.Actor{}); !errors.Is(err, routing.ErrInvalid) {
		t.Fatalf("missing deletion IDs: %v", err)
	}
	empty.DeletedIDs = []string{saved.Items[0].ID, saved.Items[1].ID}
	if _, err := svc.ApplySet(ctx, empty, routing.Actor{}); !errors.Is(err, routing.ErrInUse) {
		t.Fatalf("digest history: %v", err)
	}
	saved.Items[0].Targets = saved.Items[1].Targets
	if _, err := svc.ApplySet(ctx, routing.Set{Version: version, Items: saved.Items}, routing.Actor{}); !errors.Is(err, routing.ErrInvalid) {
		t.Fatalf("foreign target: %v", err)
	}
	current, err := svc.List(ctx)
	if err != nil || routing.NewSet(current, nil).Version != version || svc.Revision() != 1 {
		t.Fatal("partial change escaped rollback")
	}
	current[1].Targets[0].AggregateWindowMS = 30000
	if _, err = svc.ApplySet(ctx, routing.Set{Version: version, Items: current}, routing.Actor{}); err != nil {
		t.Fatal(err)
	}
	var enabled bool
	if err = db.Read.QueryRow("SELECT enabled FROM routing_rule_targets WHERE id=?", saved.Items[1].Targets[0].ID).Scan(&enabled); err != nil || enabled {
		t.Fatalf("old digest target: %t %v", enabled, err)
	}
}

func TestRouteSetConcurrentWriters(t *testing.T) {
	_, svc := newRouteSet(t)
	ctx := t.Context()
	results := make(chan error, 2)
	for _, name := range []string{"a", "b"} {
		go func() {
			_, err := svc.ApplySet(ctx, routing.Set{Version: routing.NewSet([]routing.Rule{}, nil).Version, Items: []routing.Rule{{Name: name, Enabled: true}}}, routing.Actor{})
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
	items, err := svc.ApplySet(ctx, routing.Set{Version: routing.NewSet([]routing.Rule{}, nil).Version, Items: []routing.Rule{
		{Name: "rule", Enabled: true, Targets: []routing.Target{first, second}},
	}}, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	draft := routing.Set{Version: items.Version, Items: items.Items}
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
	draft := routing.Set{Version: routing.NewSet([]routing.Rule{}, nil).Version, Items: make([]routing.Rule, routing.MaxEnabledRules+1)}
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
	version := saved.Version
	last := len(saved.Items) - 1
	saved.Items[1], saved.Items[last] = saved.Items[last], saved.Items[1]
	saved.Items[1].Priority, saved.Items[last].Priority = 2, last+1
	_, err = svc.ApplySet(ctx, routing.Set{Version: version, Items: saved.Items}, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	live := svc.Test(routing.Message{})
	if len(live.MatchedIDs) != routing.MaxEnabledRules || live.MatchedIDs[0] != saved.Items[1].ID {
		t.Fatalf("reorder not active: %v", live.MatchedIDs)
	}
}

func TestRouteSetCanvasLayout(t *testing.T) {
	_, svc := newRouteSet(t)
	ctx := t.Context()
	first, second := routing.Point{X: 10.5, Y: -30}, routing.Point{X: 5, Y: 40}
	draft := routing.Set{
		Version: routing.NewSet([]routing.Rule{}, nil).Version,
		Items:   []routing.Rule{{Name: "one", Priority: 10}, {Name: "two", Priority: 20}},
		Layout: &routing.CanvasLayout{
			Rules:        []*routing.Point{&first, &second},
			ChannelNodes: map[string]routing.ChannelNode{"idle": {ChannelID: "off", Point: routing.Point{X: 500, Y: 5}}},
			TargetNodes:  [][]string{{}, {}},
		},
	}
	saved, err := svc.ApplySet(ctx, draft, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Items[0].ID == "" || saved.Layout == nil || *saved.Layout.Rules[0] != first || saved.Layout.ChannelNodes["idle"].X != 500 {
		t.Fatalf("new rules and disconnected channel: %+v", saved)
	}
	saved.Layout.ChannelNodes["idle"] = routing.ChannelNode{ChannelID: "off", Point: routing.Point{X: 510, Y: 5}}
	moved, err := svc.ApplySet(ctx, saved, routing.Actor{})
	if err != nil || moved.Version == saved.Version || !saved.Items[0].UpdatedAt.Equal(moved.Items[0].UpdatedAt) {
		t.Fatalf("move: %+v %v", moved, err)
	}
	if _, err := svc.ApplySet(ctx, saved, routing.Actor{}); !errors.Is(err, routing.ErrSetConflict) {
		t.Fatalf("stale layout: %v", err)
	}
	// 只调整优先级时省略布局，位置仍应跟随对应的规则。
	moved.Items[0], moved.Items[1] = moved.Items[1], moved.Items[0]
	moved.Items[0].Priority = 5
	moved.Layout = nil
	if _, err := svc.ApplySet(ctx, moved, routing.Actor{}); err != nil {
		t.Fatal(err)
	}
	loaded, err := svc.LoadSet(ctx)
	if err != nil || loaded.Layout == nil || loaded.Items[0].ID != saved.Items[1].ID || *loaded.Layout.Rules[0] != second || loaded.Layout.ChannelNodes["idle"].X != 510 {
		t.Fatalf("layout after reorder: %+v %v", loaded, err)
	}
	loaded.Items[0].Name = "changed"
	loaded.Layout.ChannelNodes["missing"] = routing.ChannelNode{ChannelID: "missing", Point: first}
	if _, err := svc.PreviewSet(ctx, loaded, routing.Message{}); !errors.Is(err, routing.ErrInvalid) {
		t.Fatalf("preview unknown channel: %v", err)
	}
	if _, err := svc.ApplySet(ctx, loaded, routing.Actor{}); !errors.Is(err, routing.ErrInvalid) {
		t.Fatalf("save unknown channel: %v", err)
	}
	again, err := svc.LoadSet(ctx)
	if err != nil || again.Version != loaded.Version {
		t.Fatalf("unexpected partial save: %+v %v", again, err)
	}
}

func TestRouteSetDisconnectDigest(t *testing.T) {
	db, svc := newRouteSet(t)
	ctx := t.Context()
	rule, err := svc.Create(ctx, routing.Rule{Name: "summary", Targets: []routing.Target{
		{ChannelID: "on", TemplateID: "tpl", Enabled: true, DeliveryMode: "digest", AggregateWindowMS: 60000},
		{ChannelID: "off", TemplateID: "tpl", DeliveryMode: "immediate"},
	}}, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	removed := rule.Targets[0]
	if _, err := db.Write.Exec(`INSERT INTO digest_buckets(id,route_target_id,channel_id,template_id,aggregation_key,window_start_ms,window_end_ms,status,max_items,created_at_ms,updated_at_ms)
 VALUES('bucket',?,'on','tpl','group',1,2,'open',10,1,1)`, removed.ID); err != nil {
		t.Fatal(err)
	}
	draft, err := svc.LoadSet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	draft.Layout = &routing.CanvasLayout{
		Rules:        []*routing.Point{nil},
		ChannelNodes: map[string]routing.ChannelNode{"summary": {ChannelID: "on"}},
		TargetNodes:  [][]string{{"summary", ""}},
	}
	draft, err = svc.ApplySet(ctx, draft, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	draft.Items[0].Targets = rule.Targets[1:]
	draft.Layout = nil
	saved, err := svc.ApplySet(ctx, draft, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.Items[0].Targets; len(got) != 1 || got[0].ID != rule.Targets[1].ID || got[0].Enabled {
		t.Fatalf("expected only disabled target, got %+v", got)
	}
	if _, err := svc.Update(ctx, rule.ID, rule, routing.Actor{}); !errors.Is(err, routing.ErrInvalid) {
		t.Fatalf("retired target rebound: %v", err)
	}
	var count int
	if err := db.Read.QueryRow("SELECT count(*) FROM route_canvas_target_nodes").Scan(&count); err != nil || count != 0 {
		t.Fatalf("retired target still attached: %d %v", count, err)
	}
	var window int
	if err := db.Read.QueryRow(`SELECT t.aggregate_window_ms FROM digest_buckets b JOIN routing_rule_targets t ON t.id=b.route_target_id WHERE b.id='bucket' AND t.retired=1`).Scan(&window); err != nil || window != 60000 {
		t.Fatalf("lost digest history: %d %v", window, err)
	}
}

func TestRouteSetChannelInstances(t *testing.T) {
	_, svc := newRouteSet(t)
	ctx := t.Context()
	target := routing.Target{ChannelID: "on", TemplateID: "tpl", DeliveryMode: "immediate", Enabled: true}
	draft := routing.Set{Version: routing.NewSet([]routing.Rule{}, nil).Version,
		Items: []routing.Rule{{Name: "first", Enabled: true, Priority: 1, Targets: []routing.Target{target, target}}, {Name: "second", Enabled: true, Priority: 2, Targets: []routing.Target{target}}},
		Layout: &routing.CanvasLayout{
			Rules: []*routing.Point{nil, nil},
			ChannelNodes: map[string]routing.ChannelNode{
				"a":     {ChannelID: "on", Point: routing.Point{X: 10, Y: 50}},
				"b":     {ChannelID: "on", Point: routing.Point{X: 10, Y: 150}},
				"free":  {ChannelID: "on", Point: routing.Point{X: 10, Y: 250}},
				"other": {ChannelID: "off"},
			},
			TargetNodes: [][]string{{"a", "b"}, {"a"}},
		}}
	saved, err := svc.ApplySet(ctx, draft, routing.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Layout.ChannelNodes) != 4 || saved.Layout.TargetNodes[0][1] != "b" || len(svc.Test(routing.Message{}).Targets) != 1 {
		t.Fatalf("saved layout or dedup: %+v", saved.Layout)
	}
	id := saved.Items[1].Targets[0].ID
	saved.Layout.TargetNodes[1][0] = "b"
	preview, err := svc.PreviewSet(ctx, saved, routing.Message{})
	if err != nil || len(preview.Draft.Targets) != 1 || preview.Draft.Rules[1].Targets[0].Status != "duplicate" {
		t.Fatalf("trace: %+v %v", preview, err)
	}
	rewired, err := svc.ApplySet(ctx, saved, routing.Actor{})
	if err != nil || rewired.Version == saved.Version || rewired.Items[1].Targets[0].ID != id || rewired.Layout.TargetNodes[1][0] != "b" {
		t.Fatalf("rewire: %+v %v", rewired, err)
	}
	if _, err = svc.ApplySet(ctx, saved, routing.Actor{}); !errors.Is(err, routing.ErrSetConflict) {
		t.Fatalf("stale binding: %v", err)
	}

	// 整组保存时，按请求中的目标顺序将绑定转到新 ID。
	rewired.Items[1].Targets[0].DeliveryPriority = 50
	updated, err := svc.ApplySet(ctx, rewired, routing.Actor{})
	if err != nil || updated.Layout.ChannelNodes["free"].Y != 250 || updated.Layout.TargetNodes[1][0] != "b" || updated.Items[1].Targets[0].ID == id {
		t.Fatalf("changed target: %+v %v", updated, err)
	}
	// 单条编辑触发目标 ID 替换和重排，终点仍随投递目标走。
	r := updated.Items[0]
	r.Targets[0].DeliveryPriority = 88
	if _, err := svc.Update(ctx, r.ID, r, routing.Actor{}); err != nil {
		t.Fatal(err)
	}
	again, err := svc.LoadSet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for j, tgt := range again.Items[0].Targets {
		if (tgt.DeliveryPriority == 88) != (again.Layout.TargetNodes[0][j] == "a") {
			t.Fatalf("binding lost: %+v", again.Layout)
		}
	}
	again.Items[0].Name = "invalid"
	for _, row := range [][]string{{"other"}, {"unknown"}, {}} {
		again.Layout.TargetNodes[1] = row
		if _, err := svc.PreviewSet(ctx, again, routing.Message{}); !errors.Is(err, routing.ErrInvalid) {
			t.Fatalf("bad preview %v: %v", row, err)
		}
		if _, err := svc.ApplySet(ctx, again, routing.Actor{}); !errors.Is(err, routing.ErrInvalid) {
			t.Fatalf("bad binding %v: %v", row, err)
		}
	}
	current, err := svc.LoadSet(ctx)
	if err != nil || current.Version != again.Version {
		t.Fatalf("failed edits changed layout: %v", err)
	}
}

func TestRouteCanvasMigrationResetsOnlyLayout(t *testing.T) {
	db, svc := seedRouteSet(t, openSQLiteDatabase(t))
	ctx := t.Context()
	for i := range 2 {
		if _, err := svc.Create(ctx, routing.Rule{Name: "r", Priority: i, Targets: []routing.Target{
			{ChannelID: "on", TemplateID: "tpl", DeliveryMode: "immediate", Enabled: true},
		}}, routing.Actor{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Write.Exec(`
	DROP TABLE route_canvas_target_nodes;
	DROP TABLE route_canvas_nodes;
	DELETE FROM schema_migrations WHERE version=21;
	CREATE TABLE route_canvas_nodes (rule_id TEXT UNIQUE,channel_id TEXT UNIQUE,x REAL,y REAL);
	INSERT INTO route_canvas_nodes VALUES(NULL,'on',100,120),(NULL,'off',200,400);
	INSERT INTO route_canvas_nodes SELECT id,NULL,-20,30 FROM routing_rules WHERE priority=0;`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db.Write); err != nil {
		t.Fatal(err)
	}
	saved, err := svc.LoadSet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Layout != nil || len(saved.Items) != 2 {
		t.Fatalf("expected rules without layout: %+v", saved)
	}
	for _, rule := range saved.Items {
		if len(rule.Targets) != 1 || rule.Targets[0].ChannelID != "on" {
			t.Fatalf("lost target after reset: %+v", rule)
		}
	}
}
