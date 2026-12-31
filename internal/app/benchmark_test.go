package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/httpapi"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

type httpLoad struct {
	name          string
	size, clients int
	rtt           time.Duration
}

// 一次迭代为一个真实的 HTTP 请求，使用固定 -benchtime=Nx 控制积压量。
// 仅端到端场景开启内嵌 Agent，计时至全部投递提交，其余场景计时至 HTTP 202。
func BenchmarkHTTPIngest(b *testing.B) {
	for _, load := range []httpLoad{
		{"Single", 1, 1, 0}, {"Batch100", 100, 1, 0}, {"Batch500", 500, 1, 0},
		{"Body8KiB", 128, 1, 0}, {"Body60KiB", 24, 1, 0},
		{"Concurrent", 1, 16, 0}, {"Direct", 100, 1, 0}, {"Digest", 100, 1, 0},
		{"Idempotent", 100, 1, 0}, {"IdempotentHistory", 100, 1, 0},
		{"EndToEnd", 100, 4, 0}, {"EndToEndEight", 100, 4, 0}, {"EndToEndSerial", 100, 4, 0},
	} {
		b.Run(load.name, func(b *testing.B) { benchmarkHTTP(b, load, 0) })
	}
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") != "" {
		for _, rtt := range []time.Duration{time.Millisecond, 5 * time.Millisecond} {
			b.Run(rtt.String(), func(b *testing.B) { benchmarkHTTP(b, httpLoad{"Batch100", 100, 1, rtt}, 0) })
		}
	}
}

// 固定平台耗时和节点容量，只改变单通道并发，测量外部发送占用名额时的实际吞吐。
func BenchmarkHTTPSender(b *testing.B) {
	for _, concurrency := range []int{8, 32, 64} {
		b.Run(fmt.Sprintf("Concurrency%d", concurrency), func(b *testing.B) {
			benchmarkHTTP(b, httpLoad{"EndToEnd", 100, 4, 0}, concurrency)
		})
	}
}

const loadToken = "nr_live_load-test"

func (load httpLoad) channels() int {
	switch load.name {
	case "EndToEnd", "EndToEndSerial":
		return 1
	case "EndToEndEight":
		return 8
	default:
		return 0
	}
}

func seedHTTP(b *testing.B, db *storage.Database, channels int) {
	hash := sha256.Sum256([]byte(loadToken))
	_, err := db.Write.Exec(`INSERT INTO api_tokens(id,name,token_prefix,token_hash,scopes_json,allowed_channel_ids_json,rate_per_second,burst,created_at_ms,updated_at_ms)
    VALUES('token','public','prefix',?,'["messages:send","messages:send:direct"]','["channel"]',1000000,1000000,1,1)`, hash[:])
	if err != nil {
		b.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES('channel','Fake','fake',1,'{"mode":"success","delay_ms":0}',100000,100000,32,15000,3,1,1)`,
		`INSERT INTO message_templates(id,name,provider_type,format,body_template,extra_template_json,version,enabled,is_builtin,created_at_ms,updated_at_ms) VALUES('template','Fake text','fake','text','{{ .Title }}: {{ .Content }}','{}',1,1,0,1,1)`,
		`INSERT INTO routing_rules(id,name,priority,enabled,stop_on_match,match_json,created_at_ms,updated_at_ms) VALUES
        ('now','Immediate',10,1,1,'{"all":[{"field":"route_key","op":"eq","value":"now"}]}',1,1),
        ('digest','Digest',20,1,1,'{"all":[{"field":"route_key","op":"eq","value":"digest"}]}',1,1)`,
		`INSERT INTO routing_rule_targets(id,rule_id,channel_id,template_id,enabled,delivery_mode,delivery_priority,aggregate_window_ms,aggregate_key_template,aggregate_max_items,aggregate_overflow,created_at_ms,updated_at_ms) VALUES
        ('t1','now','channel','template',1,'immediate',0,NULL,NULL,100,'count_only',1,1),
        ('t2','digest','channel','template',1,'digest',0,3600000,'{{ .RouteKey }}',100,'count_only',1,1)`,
	} {
		if _, err = db.Write.Exec(query); err != nil {
			b.Fatal(err)
		}
	}
	// 不同路由键分别指向独立通道，保持每条输入只产生一次投递。
	for i := 1; i < channels; i++ {
		id := fmt.Sprintf("extra-%d", i)
		if _, err = db.Write.Exec(`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms)
			SELECT ?,?,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,1,1 FROM channels WHERE id='channel'`, id, id); err != nil {
			b.Fatal(err)
		}
		match := fmt.Sprintf(`{"all":[{"field":"route_key","op":"eq","value":"%s"}]}`, id)
		if _, err = db.Write.Exec(`INSERT INTO routing_rules(id,name,priority,enabled,stop_on_match,match_json,created_at_ms,updated_at_ms) VALUES(?,?,10,1,1,?,1,1)`, id, id, match); err != nil {
			b.Fatal(err)
		}
		if _, err = db.Write.Exec(`INSERT INTO routing_rule_targets(id,rule_id,channel_id,template_id,enabled,delivery_mode,delivery_priority,aggregate_max_items,aggregate_overflow,created_at_ms,updated_at_ms)
			VALUES(?,?,?,'template',1,'immediate',0,100,'count_only',1,1)`, id, id, id); err != nil {
			b.Fatal(err)
		}
	}
}

func (load httpLoad) idempotent() bool {
	return load.name == "Idempotent" || load.name == "IdempotentHistory"
}

func (load httpLoad) content() string {
	switch load.name {
	case "Body8KiB":
		return strings.Repeat("cpu 42%!", 1024)
	case "Body60KiB":
		return strings.Repeat("cpu 42%!", 7680)
	}
	return "cpu threshold exceeded"
}

func (load httpLoad) request() (string, string) {
	path := "/api/v2/messages"
	dst := `"route_key":"now"`
	switch load.name {
	case "Direct":
		dst = `"channel_ids":["channel"]`
	case "Digest":
		dst = `"route_key":"digest"`
	}
	messages := make([]string, load.size)
	content := load.content()
	for i := range messages {
		key := ""
		if load.idempotent() {
			key = fmt.Sprintf(`,"idempotency_key":"key-%d"`, i)
		}
		if n := load.channels(); n > 1 {
			dst = `"route_key":"now"`
			if i%n != 0 {
				dst = fmt.Sprintf(`"route_key":"extra-%d"`, i%n)
			}
		}
		messages[i] = fmt.Sprintf(`{"title":"alert-%d","content":"%s","metadata":{"host":"node-1"},"tags":["prod"],%s%s}`, i, content, dst, key)
	}
	if load.size == 1 {
		return path, messages[0]
	}
	return path + "/batch", `{"atomic":true,"messages":[` + strings.Join(messages, ",") + `]}`
}

func benchmarkHTTP(b *testing.B, load httpLoad, slowConcurrency int) {
	opts := testdb.Options(b)
	var wire *testdb.LatencyProbe
	if load.rtt > 0 {
		wire = testdb.DelayPostgres(b, &opts, load.rtt)
	}
	db, err := storage.OpenWith(b.Context(), b.TempDir(), opts)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	seedHTTP(b, db, load.channels())
	capacity := 32 * load.channels()
	if slowConcurrency > 0 {
		capacity = 64
		if _, err = db.Write.Exec(`UPDATE channels SET max_concurrency=?,config_json='{"mode":"success","delay_ms":50}' WHERE id='channel'`, slowConcurrency); err != nil {
			b.Fatal(err)
		}
	} else if load.name == "EndToEndSerial" {
		// 和单通道组共用相同的接入并发及节点容量，只限制通道一次发送一条。
		if _, err = db.Write.Exec("UPDATE channels SET max_concurrency=1 WHERE id='channel'"); err != nil {
			b.Fatal(err)
		}
	}
	a, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)), clock.System{}, ids.NewULIDGenerator(), db, testSecretManager(b), time.UTC, false, httpapi.Config{BindLoopback: true})
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if err := a.shutdown("benchmark"); err != nil {
			b.Error(err)
		}
		a.agents.Close()
		a.push.Close()
	}()
	total := load.size * b.N
	done := make(chan struct{})
	if load.channels() > 0 {
		node := agent.Node{Name: "load", GroupID: "default", Capacity: capacity, Delivery: true, Enabled: true}
		if _, err := a.agents.Change(b.Context(), agent.Change{Action: "embedded", Node: node}, channels.Actor{ID: "admin"}); err != nil {
			b.Fatal(err)
		}
		var count atomic.Int64
		a.queue.SetOnCompleted(func(c queue.Completion) {
			if c.Outcome != "success" {
				b.Errorf("completion %s", c.Outcome)
			}
			if count.Add(1) == int64(total) {
				close(done)
			}
		})
		if err := a.queue.Start(b.Context()); err != nil {
			b.Fatal(err)
		}
	}
	server := httptest.NewServer(a.server.Handler)
	defer server.Close()
	client := server.Client()
	client.Timeout = 30 * time.Second
	path, body := load.request()
	post := func() error {
		req, err := http.NewRequestWithContext(b.Context(), http.MethodPost, server.URL+path, strings.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+loadToken)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusAccepted {
			msg, _ := io.ReadAll(res.Body)
			return fmt.Errorf("HTTP %d: %s", res.StatusCode, msg)
		}
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	var history int
	if load.name == "IdempotentHistory" {
		// 在新库预热同一个查询模板，再扩充历史，覆盖 PostgreSQL 复用早期计划的情况。
		// 预热产生 100 条可重试的原消息。另加的历史记录只占用幂等键，不产生投递。
		for range 10 {
			if err := post(); err != nil {
				b.Fatal(err)
			}
		}
		for ; history < 100_000; history += 10_000 {
			if _, err := db.Write.Exec(`WITH RECURSIVE seq(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM seq WHERE n<9999),
 history AS (SELECT 'history-'||CAST(n+? AS TEXT) AS id FROM seq)
 INSERT INTO messages(id,api_token_id,request_id,idempotency_key,idempotency_hash,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
 SELECT id,'token',id,id,'hash','load','no_route',1,1,1 FROM history`, history); err != nil {
				b.Fatal(err)
			}
		}
	}
	elapsed := make([]time.Duration, b.N)
	var walStart string
	if db.Postgres() {
		if err := db.Read.QueryRow("SELECT pg_current_wal_insert_lsn()::text").Scan(&walStart); err != nil {
			b.Fatal(err)
		}
	}
	var rounds int64
	if wire != nil {
		rounds = wire.Total()
	}
	var wg sync.WaitGroup
	reportPool := testdb.PoolProbe(b, db.Write)
	b.ReportAllocs()
	b.ResetTimer()
	for worker := range min(load.clients, b.N) {
		wg.Go(func() {
			for i := worker; i < b.N; i += load.clients {
				start := time.Now()
				if err := post(); err != nil {
					b.Error(err)
					return
				}
				elapsed[i] = time.Since(start)
			}
		})
	}
	wg.Wait()
	if b.Failed() {
		return
	}
	if load.channels() > 0 {
		select {
		case <-done:
		case <-time.After(time.Minute):
			b.Fatal("delivery timeout")
		}
	}
	b.StopTimer()
	reportPool()
	slices.Sort(elapsed)
	for _, p := range []int{50, 95, 99} {
		b.ReportMetric(float64(elapsed[(p*b.N+99)/100-1].Microseconds()), fmt.Sprintf("http-p%d-us", p))
	}
	b.ReportMetric(float64(total)/b.Elapsed().Seconds(), "msg/s")
	if wire != nil {
		b.ReportMetric(float64(wire.Total()-rounds)/float64(b.N), "rounds/req")
		b.ReportMetric(float64(wire.Median()), "rounds/tx")
	}
	if db.Postgres() {
		var wal int64
		if err := db.Read.QueryRow("SELECT pg_wal_lsn_diff(pg_current_wal_insert_lsn(),?::pg_lsn)::bigint", walStart).Scan(&wal); err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(wal)/float64(b.N), "wal-B/req")
	} else if info, err := os.Stat(db.Path + "-wal"); err == nil {
		b.ReportMetric(float64(info.Size()), "wal-file-B")
	}
	if load.idempotent() {
		total = load.size
	}
	query := "SELECT count(*) FROM deliveries"
	if n := load.channels(); n > 0 {
		query += " WHERE status='succeeded'"
		var active int
		if err := db.Read.QueryRow("SELECT count(DISTINCT channel_id) FROM deliveries WHERE status='succeeded'").Scan(&active); err != nil || active != n {
			b.Fatalf("active channels=%d want %d err=%v", active, n, err)
		}
	}
	if load.name == "Digest" {
		query = "SELECT sum(item_count) FROM digest_buckets"
	}
	if slowConcurrency > 0 {
		// 从成功尝试核实延迟确实生效，避免误用未加载新配置的快速通道。
		var attempts, minimum int
		var mean float64
		err := db.Read.QueryRow(`SELECT count(provider_duration_ms),avg(provider_duration_ms),min(provider_duration_ms)
			FROM delivery_attempts WHERE outcome='success'`).Scan(&attempts, &mean, &minimum)
		if err != nil || attempts != total || minimum < 49 {
			b.Fatalf("attempts=%d want=%d min=%d ms err=%v", attempts, total, minimum, err)
		}
		b.ReportMetric(mean, "send-ms")
		b.ReportMetric(float64(minimum), "min-send-ms")
		b.ReportMetric(float64(slowConcurrency), "concurrency")
		reportSenderStages(b, a)
	}
	var messages, targets int
	err = db.Read.QueryRow("SELECT (SELECT count(*) FROM messages),("+query+")").Scan(&messages, &targets)
	if err != nil || messages != total+history || targets != total {
		b.Fatalf("messages=%d want %d targets=%d want %d err=%v", messages, total+history, targets, total, err)
	}
	if load.name == "Body8KiB" || load.name == "Body60KiB" {
		// 大正文会跨越 SQL 分片边界，计时后确认每条原文和渲染后的投递都完整落库。
		payload := "d.rendered_payload_json"
		if db.Postgres() {
			payload += "::json"
		}
		var intact int
		err := db.Read.QueryRow(`SELECT count(*) FROM messages m JOIN deliveries d ON d.message_id=m.id
		    WHERE m.content=? AND (`+payload+` ->> 'body') = m.title || ': ' || m.content`, load.content()).Scan(&intact)
		if err != nil || intact != total {
			b.Fatalf("intact payloads=%d want %d err=%v", intact, total, err)
		}
	}
}

func reportSenderStages(b *testing.B, a *App) {
	b.Helper()
	// 最后一条完成回调先于本批的 complete 计数。停表后等写回协程退出再采样，
	// 以便区分平台变慢和同一批发送拆成多笔事务提交。
	if err := a.queue.Close(b.Context()); err != nil {
		b.Fatal(err)
	}
	families, err := a.metrics.Registry.Gather()
	if err != nil {
		b.Fatal(err)
	}
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			switch family.GetName() {
			case "notifyrelay_queue_stage_duration_seconds":
				for _, label := range metric.GetLabel() {
					if label.GetName() == "stage" {
						h := metric.GetHistogram()
						b.ReportMetric(float64(h.GetSampleCount()), label.GetValue()+"-calls")
						b.ReportMetric(h.GetSampleSum()*1000, label.GetValue()+"-ms-total")
					}
				}
			case "notifyrelay_queue_combined_cycles_total":
				b.ReportMetric(metric.GetCounter().GetValue(), "combined-cycles")
			case "notifyrelay_queue_refill_claims_total":
				b.ReportMetric(metric.GetCounter().GetValue(), "refilled")
			}
		}
	}
}

type routeLoad []routing.Rule

func (r routeLoad) LoadEnabled(context.Context) ([]routing.Rule, error) { return r, nil }

// 三组规则都只命中最后一条，分别覆盖来源、短列表和必须逐条检查的正文条件。
func BenchmarkRouteMatch(b *testing.B) {
	for _, name := range []string{"Source", "ShortList", "Contains"} {
		b.Run(name, func(b *testing.B) {
			rules := make(routeLoad, routing.MaxEnabledRules)
			for i := range rules {
				key := fmt.Sprintf("service-%d", i)
				required := routing.Condition{Field: "source", Op: "eq", Value: key}
				switch name {
				case "ShortList":
					required = routing.Condition{Field: "route_key", Op: "in", Value: []string{"common", key, "other"}}
				case "Contains":
					required = routing.Condition{Field: "content", Op: "contains", Value: "[" + key + "]"}
				}
				rules[i] = routing.Rule{
					ID: key, Name: key, Priority: i, Enabled: true,
					Match:   routing.MatchSpec{All: []routing.Condition{required}},
					Targets: []routing.Target{{ChannelID: "ch", TemplateID: key, Enabled: true, DeliveryMode: "immediate"}},
				}
			}
			registry := routing.NewRegistry(rules)
			if err := registry.Reload(b.Context()); err != nil {
				b.Fatal(err)
			}
			id := rules[len(rules)-1].ID
			msg := routing.Message{Source: id, RouteKey: id, Content: "alert [" + id + "]"}
			b.ReportAllocs()
			for b.Loop() {
				got := registry.Match(msg)
				if len(got.MatchedIDs) != 1 || got.MatchedIDs[0] != id || len(got.Targets) != 1 || got.Targets[0].TemplateID != id {
					b.Fatal("unexpected route", got.MatchedIDs)
				}
			}
		})
	}
}

func BenchmarkRouteRender(b *testing.B) {
	rules := make(routeLoad, 200)
	for i := range rules {
		key := fmt.Sprintf("ops-%d", i)
		rules[i] = routing.Rule{ID: key, Name: key, Enabled: true, Match: routing.MatchSpec{
			All:  []routing.Condition{{Field: "route_key", Op: "eq", Value: key}, {Field: "metadata.service.name", Op: "eq", Value: "api"}},
			Any:  []routing.Condition{{Field: "tags", Op: "contains", Value: "prod"}, {Field: "source", Op: "eq", Value: "app"}},
			None: []routing.Condition{{Field: "level", Op: "eq", Value: "debug"}},
		}}
	}
	registry := routing.NewRegistry(rules)
	if err := registry.Reload(b.Context()); err != nil {
		b.Fatal(err)
	}
	msg := routing.Message{RouteKey: "ops-199", Tags: []string{"prod"}, Metadata: map[string]any{"service": map[string]any{"name": "api"}}}
	engine := templates.NewEngine(time.UTC)
	draft := templates.Draft{Format: "text", TitleTemplate: `{{.Title}}`, BodyTemplate: `{{if hasTag "prod"}}{{metadata "service.name"}}{{end}} {{.Content}}`}
	input := templates.TemplateMessage{Title: "alert", Content: "cpu", Tags: msg.Tags, Metadata: msg.Metadata}
	b.ReportAllocs()
	for b.Loop() {
		if len(registry.Match(msg).MatchedIDs) != 1 {
			b.Fatal("unexpected match")
		}
		if _, err := engine.Render("t", 1, draft, input); err != nil {
			b.Fatal(err)
		}
	}
}

// 使用真实的 Webhook 内置模板和通道请求体模板，计至最终载荷编码。排除数据库和网络。
func BenchmarkWebhookRender(b *testing.B) {
	engine := templates.NewEngine(time.UTC)
	provider, err := builtin.MustRegistry().Provider("generic_webhook")
	if err != nil {
		b.Fatal(err)
	}
	var draft templates.Draft
	for _, t := range templates.DefaultTemplates(time.Unix(0, 0)) {
		if t.ID == "builtin.generic.json" {
			draft = t.Draft
			break
		}
	}
	msg := templates.SampleMessage()
	for _, tc := range []struct{ name, source string }{
		{"Default", `{{ .Body }}`},
		{"Custom", `{"payload":{{ .Body }},"title":{{ json .Title }}}`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			input := providers.RenderInput{Message: msg, Config: map[string]any{"body_template": tc.source}}
			b.ReportAllocs()
			var body string
			for b.Loop() {
				out, err := engine.Render("builtin.generic.json", 1, draft, msg)
				if err != nil {
					b.Fatal(err)
				}
				payload, err := provider.Render(b.Context(), input, providers.CompiledTemplate{Value: out})
				if err != nil {
					b.Fatal(err)
				}
				body = payload.Value.(map[string]any)["body"].(string)
				if _, err = json.Marshal(payload.Value); err != nil {
					b.Fatal(err)
				}
			}
			if len(body) == 0 || !json.Valid([]byte(body)) {
				b.Fatal("invalid request body", body)
			}
		})
	}
}
