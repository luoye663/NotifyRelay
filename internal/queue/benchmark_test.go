package queue_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/fake"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

// 固定积压量，排除 HTTP 接收和模板渲染，单独测量队列从领取到提交的开销。
func BenchmarkFakeBacklog(b *testing.B) {
	benchmarkFakeBacklog(b, backlog{channels: 1, concurrency: 32})
}

func BenchmarkFakeBacklogEightChannels(b *testing.B) {
	benchmarkFakeBacklog(b, backlog{channels: 8, concurrency: 32})
}

// 同一通道前半段已过期，后半段仍可发送。单独记录有效任务的完成时间。
func BenchmarkQueueExpiryBurst(b *testing.B) {
	benchmarkFakeBacklog(b, backlog{channels: 1, concurrency: 32, expired: true})
}

// 每次只放行一条任务，从更新可领取时间到结果提交，测量低负载延迟。
func BenchmarkQueueLowLoad(b *testing.B) {
	benchmarkFakeBacklog(b, backlog{channels: 1, concurrency: 32, single: true})
}

func BenchmarkPostgresQueueLatency(b *testing.B) {
	benchmarkPostgresLatency(b, backlog{channels: 1, concurrency: 32})
}

func BenchmarkPostgresExpiryLatency(b *testing.B) {
	benchmarkPostgresLatency(b, backlog{channels: 1, concurrency: 32, expired: true})
}

// 消息预先存在。上一条写回后再插入下一条待发任务，测量经常清空队列的通道。
func BenchmarkPostgresQueueTrickle(b *testing.B) {
	benchmarkPostgresLatency(b, backlog{channels: 1, concurrency: 32, insertEach: true})
}

func benchmarkPostgresLatency(b *testing.B, spec backlog) {
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") == "" {
		b.Skip("requires PostgreSQL")
	}
	for _, rtt := range []time.Duration{time.Millisecond, 5 * time.Millisecond} {
		b.Run(rtt.String(), func(b *testing.B) {
			workload := spec
			workload.rtt = rtt
			benchmarkFakeBacklog(b, workload)
		})
	}
}

// 分别控制统计信息、总并发和单通道批量大小，避免把八倍并发的收益归因于通道数。
func BenchmarkPostgresQueueControls(b *testing.B) {
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") == "" {
		b.Skip("requires PostgreSQL")
	}
	b.Run("Analyzed", func(b *testing.B) { benchmarkFakeBacklog(b, backlog{channels: 1, concurrency: 32, analyze: true}) })
	b.Run("EightByFour", func(b *testing.B) { benchmarkFakeBacklog(b, backlog{channels: 8, concurrency: 4}) })
	b.Run("OneBy64", func(b *testing.B) { benchmarkFakeBacklog(b, backlog{channels: 1, concurrency: 64}) })
}

type backlog struct {
	channels, concurrency                int
	analyze, expired, single, insertEach bool
	rtt                                  time.Duration
}

type benchmarkStore struct {
	storage.QueueStore
	cycles []time.Duration
	n      atomic.Int64
}

func (s *benchmarkStore) CompleteAndClaim(ctx context.Context, batch []queue.Completion, req queue.ClaimRequest) ([]queue.ClaimedDelivery, error) {
	start := time.Now()
	items, err := s.QueueStore.CompleteAndClaim(ctx, batch, req)
	if err == nil && len(batch) > 0 {
		s.cycles[s.n.Add(1)-1] = time.Since(start)
	}
	return items, err
}

func benchmarkFakeBacklog(b *testing.B, spec backlog) {
	opts := testdb.Options(b)
	var wire *testdb.LatencyProbe
	if spec.rtt > 0 {
		wire = testdb.DelayPostgres(b, &opts, spec.rtt)
	}
	db, err := storage.OpenWith(b.Context(), b.TempDir(), opts)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	registry := providers.NewRegistry()
	if err := registry.Register(fake.New()); err != nil {
		b.Fatal(err)
	}
	for i := range spec.channels {
		if _, err = db.Write.Exec(`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES(?,'fake','fake',1,'{"mode":"success","delay_ms":0}',10000,10000,?,1000,3,1,1)`, fmt.Sprintf("fake-%d", i), spec.concurrency); err != nil {
			b.Fatal(err)
		}
	}
	idExpr := "printf('%026d',n)"
	if db.Postgres() {
		idExpr = "lpad(n::text,26,'0')"
	}
	if spec.expired {
		if _, err = db.Write.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?)
 INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,expires_at_ms,created_at_ms,updated_at_ms)
 SELECT 'old-'||n,-n,'expired','routed',0,1,0,0 FROM seq`, b.N); err != nil {
			b.Fatal(err)
		}
	}
	if _, err = db.Write.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?)
 INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
 SELECT `+idExpr+`,n,'load','routed',1,1,1 FROM seq`, b.N); err != nil {
		b.Fatal(err)
	}
	if !spec.insertEach {
		// 对照两版时使用同一套基准。按各自库结构模拟即时投递，避免给基线增加字段或改写历史。
		var extraColumn, extraValue string
		if spec.expired {
			rows, err := db.Read.Query("SELECT * FROM deliveries LIMIT 0")
			if err != nil {
				b.Fatal(err)
			}
			columns, err := rows.Columns()
			rows.Close()
			if err != nil {
				b.Fatal(err)
			}
			if slices.Contains(columns, "message_expires_at_ms") {
				extraColumn, extraValue = ",message_expires_at_ms", ",expires_at_ms"
			}
		}
		if _, err = db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms`+extraColumn+`)
 SELECT id,id,'fake-' || (cast(request_id as integer) % ?),'fake','fake',1,'pending','{"body":"load"}','hash',3,scheduled_at_ms,1,1`+extraValue+` FROM messages`, spec.channels); err != nil {
			b.Fatal(err)
		}
		if spec.single {
			if _, err = db.Write.Exec("UPDATE deliveries SET available_at_ms=?", time.Now().Add(time.Hour).UnixMilli()); err != nil {
				b.Fatal(err)
			}
		}
	}
	if spec.analyze {
		// 业务账号没有表所有权。只在计时前用临时库的维护账号更新统计信息。
		owner, err := postgres.Connect(b.Context(), db.Options, true)
		if err != nil {
			b.Fatal(err)
		}
		_, err = owner.ExecContext(b.Context(), "ANALYZE messages; ANALYZE deliveries; ANALYZE delivery_attempts")
		owner.Close()
		if err != nil {
			b.Fatal(err)
		}
	}
	var ping time.Duration
	if wire != nil {
		start := time.Now()
		for range 10 {
			if err := db.Read.PingContext(b.Context()); err != nil {
				b.Fatal(err)
			}
		}
		ping = time.Since(start) / 10
	}
	store := &benchmarkStore{QueueStore: storage.QueueStore{DB: db}, cycles: make([]time.Duration, b.N)}
	m := queue.NewManager(store, registry, nil, clock.System{}, ids.NewULIDGenerator(), slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	done := make(chan struct{})
	one := make(chan time.Time, 1)
	var count atomic.Int64
	var start time.Time
	finished := make([]time.Duration, b.N)
	oneAtATime := spec.single || spec.insertEach
	m.SetOnCompleted(func(c queue.Completion) {
		i := count.Add(1)
		if i > int64(b.N) {
			b.Error("unexpected completion")
			return
		}
		if oneAtATime {
			one <- time.Now()
		} else {
			finished[i-1] = time.Since(start)
		}
		if i == int64(b.N) {
			close(done)
		}
	})
	reportPool := testdb.PoolProbe(b, db.Write)
	b.ReportAllocs()
	b.ResetTimer()
	start = time.Now()
	if err := m.Start(b.Context()); err != nil {
		b.Fatal(err)
	}
	defer m.Close(context.Background())
	release := "UPDATE deliveries SET available_at_ms=1 WHERE id=?"
	if spec.insertEach {
		release = `INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
 SELECT id,id,'fake-0','fake','fake',1,'pending','{"body":"load"}','hash',3,1,1,1 FROM messages WHERE id=?`
	}
	for i := 0; oneAtATime && i < b.N; i++ {
		b.StopTimer()
		time.Sleep(24 * time.Millisecond)
		b.StartTimer()
		sent := time.Now()
		if _, err := db.Write.Exec(release, fmt.Sprintf("%026d", i+1)); err != nil {
			b.Fatal(err)
		}
		m.Wake("fake-0")
		select {
		case at := <-one:
			finished[i] = at.Sub(sent)
		case <-time.After(10 * time.Second):
			b.Fatal("single delivery timed out")
		}
	}
	select {
	case <-done:
	case <-time.After(2 * time.Minute):
		b.Error("queue drain timed out")
	}
	// 计时包含清理排空。有效任务的 P95 不受最后几批清理和停机的影响。
	if spec.expired {
		for {
			var pending int
			if err := db.Read.QueryRow("SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1").Scan(&pending); err != nil {
				b.Fatal(err)
			}
			if pending == 0 || time.Since(start) > 2*time.Minute {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if err := m.Close(context.Background()); err != nil {
		b.Fatal(err)
	}
	b.StopTimer()
	reportPool()
	slices.Sort(finished)
	b.ReportMetric(float64(finished[len(finished)-1-len(finished)/20].Microseconds()), "valid-p95-us")
	if spec.expired {
		// 靠前的有效任务受过期积压影响最大，整轮 P95 容易掩盖启动时的等待。
		b.ReportMetric(float64(finished[(len(finished)-1)/10].Microseconds()), "valid-p10-us")
	}
	cycles := store.cycles[:store.n.Load()]
	if len(cycles) > 0 {
		slices.Sort(cycles)
		b.ReportMetric(float64(cycles[len(cycles)-1-len(cycles)/20].Microseconds()), "cycle-p95-us")
		b.ReportMetric(float64(cycles[len(cycles)-1-len(cycles)/100].Microseconds()), "cycle-p99-us")
	}
	if wire != nil {
		b.ReportMetric(float64(ping.Microseconds()), "ping-us")
		b.ReportMetric(float64(wire.Median()), "rounds/tx")
	}
	if spec.expired {
		var cancelled, expired int
		var last int64
		if err := db.Read.QueryRow(`SELECT count(*),coalesce(max(d.completed_at_ms),0),
		    (SELECT count(*) FROM messages WHERE status='cancelled')
		    FROM deliveries d WHERE d.status='cancelled' AND d.last_error_code='MESSAGE_EXPIRED' AND d.attempt_count=0`).Scan(&cancelled, &last, &expired); err != nil {
			b.Fatal(err)
		}
		if cancelled != b.N || expired != b.N {
			b.Fatalf("expired=%d cancelled=%d want %d", expired, cancelled, b.N)
		}
		b.ReportMetric(float64(last-start.UnixMilli()), "expiry-ms")
	}
	var completed, succeeded, attempts int
	if err := db.Read.QueryRow(`SELECT (SELECT count(*) FROM messages WHERE status='completed'),
        (SELECT count(*) FROM deliveries WHERE status='succeeded'),
        (SELECT count(*) FROM delivery_attempts WHERE outcome='success')`).Scan(&completed, &succeeded, &attempts); err != nil {
		b.Fatal(err)
	}
	if completed != b.N || succeeded != b.N || attempts != b.N {
		b.Fatalf("want %d, got completed=%d succeeded=%d successful attempts=%d", b.N, completed, succeeded, attempts)
	}
}
