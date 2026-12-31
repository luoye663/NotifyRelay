package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/httpapi"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

// b.N 是总通道数，最多 8 个 Fake 通道各有一条待发消息。计时从队列启动到
// 这些投递全部成功写回，观察大量空通道是否占用数据库连接、阻塞首轮投递。
func BenchmarkQueueStartup(b *testing.B) {
	b.Run("Agent", func(b *testing.B) { benchmarkQueueStartup(b, "fake", false) })
	b.Run("Device", func(b *testing.B) { benchmarkQueueStartup(b, "notifyrelay", false) })
	b.Run("Skew", func(b *testing.B) { benchmarkQueueStartup(b, "fake", true) })
}

func benchmarkQueueStartup(b *testing.B, idle string, skew bool) {
	db, err := storage.OpenWith(b.Context(), b.TempDir(), testdb.Options(b))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	active := min(b.N, 8)
	if _, err = db.Write.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?)
 INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms)
 SELECT 'ch-'||n,'load',CASE WHEN n<=8 THEN 'fake' ELSE ? END,1,
   CASE WHEN n<=8 THEN '{"mode":"success","delay_ms":0}' ELSE '{}' END,100,100,4,1000,3,1,1 FROM seq`, b.N, idle); err != nil {
		b.Fatal(err)
	}
	for _, q := range []string{
		`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<8)
   INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
   SELECT c.id,c.id,'load','routed',1,1,1 FROM seq JOIN channels c ON c.id='ch-'||n`,
		`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
   SELECT id,id,id,'load','fake',1,'pending','{"body":"load"}','hash',3,1,1,1 FROM messages`,
	} {
		if _, err := db.Write.Exec(q); err != nil {
			b.Fatal(err)
		}
	}
	if skew {
		seedSkewedDeliveries(b, db)
	}
	a, err := New(slog.New(slog.DiscardHandler), clock.System{}, ids.NewULIDGenerator(), db, testSecretManager(b), time.UTC, false, httpapi.Config{BindLoopback: true})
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
	node := agent.Node{Name: "load", GroupID: "default", Capacity: 32, Delivery: true, Enabled: true}
	if _, err = a.agents.Change(b.Context(), agent.Change{Action: "embedded", Node: node}, channels.Actor{ID: "admin"}); err != nil {
		b.Fatal(err)
	}
	done := make(chan queue.Completion, active)
	a.queue.SetOnCompleted(func(c queue.Completion) { done <- c })
	ctx, cancel := context.WithTimeout(b.Context(), 30*time.Second)
	defer cancel()
	b.ReportAllocs()
	b.ResetTimer()
	start := time.Now()
	if err = a.queue.Start(ctx); err != nil {
		b.Fatal(err)
	}
	seen := map[string]bool{}
	var first time.Duration
	for i := range active {
		select {
		case item := <-done:
			if item.Outcome != "success" || seen[item.ChannelID] {
				b.Fatalf("unexpected completion %+v", item)
			}
			seen[item.ChannelID] = true
			if i == 0 {
				first = time.Since(start)
			}
		case <-ctx.Done():
			b.Fatal(ctx.Err())
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(first.Microseconds()), "first-us")
	var succeeded, attempts int
	if err = db.Read.QueryRow(`SELECT (SELECT count(*) FROM deliveries WHERE id=channel_id AND status='succeeded'),
	     (SELECT count(*) FROM delivery_attempts WHERE outcome='success')`).Scan(&succeeded, &attempts); err != nil || succeeded != active || attempts != active {
		b.Fatal(succeeded, attempts, err)
	}
}

// 单个通道积累 9 万条历史和 1 万条未来任务。刷新统计信息，覆盖优化器
// 按热门通道估算所有通道的命中率，导致每个空通道都顺序扫表的场景。
func seedSkewedDeliveries(b *testing.B, db *storage.Database) {
	b.Helper()
	if _, err := db.Write.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<100000)
		INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
		SELECT 'history-'||n,n,'load',CASE WHEN n<=10000 THEN 'routed' ELSE 'completed' END,
		       CASE WHEN n<=10000 THEN CAST(? AS BIGINT) ELSE 1 END,1,1 FROM seq`, time.Now().Add(time.Hour).UnixMilli()); err != nil {
		b.Fatal(err)
	}
	if _, err := db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
	    SELECT id,id,'ch-1','load','fake',1,CASE WHEN status='routed' THEN 'pending' ELSE 'succeeded' END,'{}','hash',3,scheduled_at_ms,1,1
	    FROM messages WHERE id LIKE 'history-%'`); err != nil {
		b.Fatal(err)
	}
	if !db.Postgres() {
		if _, err := db.Write.Exec("ANALYZE"); err != nil {
			b.Fatal(err)
		}
		return
	}
	owner, err := postgres.Connect(b.Context(), db.Options, true)
	if err != nil {
		b.Fatal(err)
	}
	defer owner.Close()
	if _, err = owner.ExecContext(b.Context(), "ANALYZE messages; ANALYZE deliveries; ANALYZE channels"); err != nil {
		b.Fatal(err)
	}
}
