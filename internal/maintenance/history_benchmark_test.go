package maintenance

import (
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/digest"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

type historyClock struct{ now time.Time }

func (c *historyClock) Now() time.Time { return c.now }

// 百万条外部消息及其成功投递，均匀覆盖最近六天，另有一万个已发布的摘要。
// 保留真实索引、全文检索和外键，建库和数据准备排除在子基准计时之外。
func seedHistory(b *testing.B, db *storage.Database, now time.Time) {
	b.Helper()
	exec := func(query string, args ...any) {
		b.Helper()
		if _, err := db.Write.ExecContext(b.Context(), query, args...); err != nil {
			b.Fatal(err)
		}
	}
	exec(`INSERT INTO api_tokens(id,name,token_prefix,token_hash,scopes_json,created_at_ms,updated_at_ms)
 VALUES('token','public','prefix',?,'["messages:send"]',1,1)`, make([]byte, 32))
	exec(`INSERT INTO channels(id,name,provider_type,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('channel','Fake','fake',1000,1000,1,1)`)
	exec(`INSERT INTO routing_rules(id,name,priority,enabled,stop_on_match,match_json,created_at_ms,updated_at_ms) VALUES('r','Digest',10,1,1,'{}',1,1)`)
	exec(`INSERT INTO routing_rule_targets(id,rule_id,channel_id,delivery_mode,aggregate_window_ms,created_at_ms,updated_at_ms) VALUES('t','r','channel','digest',60000,1,1)`)
	const sequence = `WITH RECURSIVE seq(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM seq WHERE n<9999),
 history AS (SELECT CAST(n+?1 AS TEXT) AS id,CAST(?2 AS BIGINT)+(n+?1)*500 AS at_ms FROM seq) `
	from := now.Add(-6 * 24 * time.Hour).UnixMilli()
	for offset := 0; offset < 1000000; offset += 10000 {
		exec(sequence+`INSERT INTO messages(id,api_token_id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
 SELECT id,'token',id,'cpu alert','completed',at_ms,at_ms,at_ms FROM history`, offset, from)
		exec(sequence+`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
 SELECT id,id,'channel','Fake','fake',1,'succeeded','{}','hash',3,at_ms,at_ms,at_ms FROM history`, offset, from)
	}
	exec(`INSERT INTO digest_buckets(id,route_target_id,channel_id,aggregation_key,window_start_ms,window_end_ms,status,item_count,max_items,output_message_id,created_at_ms,updated_at_ms)
 SELECT id,'t','channel','key',created_at_ms,created_at_ms+60000,'flushed',100,100,id,created_at_ms,updated_at_ms FROM messages WHERE CAST(id AS INTEGER)%100=0`)
	if !db.Postgres() {
		exec("ANALYZE")
		return
	}
	owner, err := postgres.Connect(b.Context(), db.Options, true)
	if err != nil {
		b.Fatal(err)
	}
	defer owner.Close()
	if _, err = owner.ExecContext(b.Context(), "ANALYZE messages; ANALYZE deliveries; ANALYZE digest_buckets"); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkHistory(b *testing.B) {
	service, db := newTestService(b, testdb.Options(b))
	seedHistory(b, db, service.clock.Now())
	b.Run("Overview", func(b *testing.B) {
		clock := &historyClock{service.clock.Now()}
		admin := management.New(storage.ManagementStore{DB: db}, clock)
		digests := digest.NewService(storage.DigestStore{DB: db}, clock)
		b.ReportAllocs()
		var cold time.Duration
		// 包含首次冷查询，随后每六秒模拟一次刷新。20 次覆盖两个完整的一分钟窗口。
		for b.Loop() {
			start := time.Now()
			d, err := admin.Dashboard(b.Context())
			if err != nil || d.Deliveries["succeeded"] != 1000000 {
				b.Fatal(d, err)
			}
			trend, err := admin.Trends(b.Context(), 7*24*time.Hour)
			if err != nil {
				b.Fatal(err)
			}
			var total int64
			for _, slot := range trend.Buckets {
				total += slot.Ingest
			}
			if total != 1000000 {
				b.Fatal(total)
			}
			a, err := digests.Dashboard(b.Context())
			if err != nil || a.OutputDeliveries != 10000 {
				b.Fatal(a, err)
			}
			if cold == 0 {
				cold = time.Since(start)
			}
			clock.now = clock.now.Add(6 * time.Second)
		}
		b.ReportMetric(float64(cold.Microseconds()), "first-us")
	})
	b.Run("RetentionIdle", func(b *testing.B) {
		for b.Loop() {
			n, err := service.RunRetentionOnce(b.Context())
			if n != 0 || err != nil {
				b.Fatal(n, err)
			}
		}
	})
}
