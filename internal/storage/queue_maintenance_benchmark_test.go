package storage_test

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

func maintenanceFixture(b *testing.B, rtt time.Duration, channels, messages int) (*storage.Database, *testdb.LatencyProbe) {
	b.Helper()
	opts := testdb.Options(b)
	var wire *testdb.LatencyProbe
	if rtt > 0 {
		wire = testdb.DelayPostgres(b, &opts, rtt)
	}
	db, err := storage.OpenWith(b.Context(), b.TempDir(), opts)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { db.Close() })
	const numbers = `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?) `
	if _, err = db.Write.Exec(numbers+`INSERT INTO channels(id,name,provider_type,enabled,rate_per_second,burst,created_at_ms,updated_at_ms)
        SELECT 'c-'||n,'Fake','fake',1,10000,10000,1,1 FROM seq`, channels); err != nil {
		b.Fatal(err)
	}
	if _, err = db.Write.Exec(numbers+`INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
        SELECT 'm-'||n,n,'load','routed',1,1,1 FROM seq`, messages); err != nil {
		b.Fatal(err)
	}
	return db, wire
}

// 按控制台上限每批处理 100 条死信。通过 Service 入口计入查找待唤醒通道的成本，
// 在计时结束后核对原任务、新任务、尝试、消息状态、队列计数和逐条审计。
func BenchmarkDeadLetter(b *testing.B) {
	for _, action := range []string{"Replay", "Cancel"} {
		b.Run(action, func(b *testing.B) { benchmarkDeadLetter(b, action == "Replay", 0) })
		if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") != "" {
			b.Run(action+"1ms", func(b *testing.B) { benchmarkDeadLetter(b, action == "Replay", time.Millisecond) })
		}
	}
}

func benchmarkDeadLetter(b *testing.B, replay bool, rtt time.Duration) {
	const size = 100
	n := b.N * size
	db, wire := maintenanceFixture(b, rtt, 8, n)
	for _, query := range []string{
		`UPDATE messages SET status='failed'`,
		`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms,attempt_count,completed_at_ms)
		  SELECT id,id,'c-'||(1+cast(request_id AS INTEGER)%8),'Fake','fake',1,'dead','{}','hash',3,1,1,2,1,2 FROM messages`,
		`INSERT INTO delivery_attempts(id,delivery_id,attempt_no,lease_token,started_at_ms,finished_at_ms,outcome,created_at_ms)
		  SELECT id||':1',id,1,id,1,2,'permanent_failure',1 FROM deliveries`,
	} {
		if _, err := db.Write.Exec(query); err != nil {
			b.Fatal(err)
		}
	}
	service := queue.NewService(storage.QueueStore{DB: db}, clock.Fixed{Time: time.UnixMilli(10)}, ids.NewULIDGenerator())
	wakes := 0
	service.SetOnChange(func(channels ...string) { wakes += len(channels) })
	actor := queue.Actor{ID: "admin", RequestID: "batch"}
	input := make([]string, n)
	for i := range input {
		input[i] = "m-" + strconv.Itoa(i+1)
	}
	var start int64
	if wire != nil {
		start = wire.Total()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < n; i += size {
		created, err := service.Batch(b.Context(), input[i:i+size], replay, actor)
		if err != nil || (replay && len(created) != size) || (!replay && len(created) != 0) {
			b.Fatalf("batch at %d created %d, error %v", i, len(created), err)
		}
	}
	b.StopTimer()
	if wire != nil {
		b.ReportMetric(float64(wire.Total()-start)/float64(b.N), "rounds/req")
	}
	wantOld, wantStatus, wantNew, wantWakes := "cancelled", "cancelled", 0, 0
	if replay {
		wantOld, wantStatus, wantNew, wantWakes = "dead", "routed", n, 8*b.N
	}
	var original, created, attempts, messages, audits, pending int
	err := db.Read.QueryRow(`SELECT
	   (SELECT count(*) FROM deliveries WHERE replay_of_delivery_id IS NULL AND status=?),
	   (SELECT count(*) FROM deliveries WHERE replay_of_delivery_id=message_id AND status='pending'),
	   (SELECT count(*) FROM delivery_attempts WHERE outcome='permanent_failure'),
	   (SELECT count(*) FROM messages WHERE status=? AND updated_at_ms=10),
	   (SELECT count(*) FROM audit_logs WHERE request_id='batch'),
	   (SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1)`, wantOld, wantStatus).
		Scan(&original, &created, &attempts, &messages, &audits, &pending)
	if err != nil || original != n || created != wantNew || attempts != n || messages != n || audits != n+b.N || pending != wantNew || wakes != wantWakes {
		b.Fatal(original, created, attempts, messages, audits, pending, wakes, err)
	}
}

// 每分钟对账一次。分别覆盖少数通道积压、稀疏到期，以及每个通道都有任务的情况。
func BenchmarkQueueDiscovery(b *testing.B) {
	for _, c := range []struct {
		name                     string
		channels, messages, want int
	}{
		{"Dense", 8, 100000, 8}, {"Sparse", 4096, 8, 8}, {"Idle", 4096, 8, 0},
		{"Scheduled", 4096, 4096, 0}, {"All", 4096, 4096, 4096},
	} {
		b.Run(c.name, func(b *testing.B) {
			db, _ := maintenanceFixture(b, 0, c.channels, c.messages)
			if _, err := db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
            SELECT id,id,'c-'||(1+cast(request_id AS INTEGER)%?),'Fake','fake',1,'pending','{}','hash',3,1,1,1 FROM messages`, c.channels); err != nil {
				b.Fatal(err)
			}
			store := storage.QueueStore{DB: db}
			now := time.UnixMilli(10)
			if c.want == 0 {
				now = time.UnixMilli(0)
			}
			b.ReportAllocs()
			for b.Loop() {
				ids, err := store.DiscoverDue(b.Context(), now)
				if err != nil || len(ids) != c.want {
					b.Fatalf("matched %d channels, want %d: %v", len(ids), c.want, err)
				}
			}
		})
	}
}

// 按时间写入历史，在队列为空时采集统计信息，再突然加入一批到期任务。
// 每次只领取 32 条，避免全局到期索引先回查、排序所有待领消息的开销被摊薄。
func BenchmarkPostgresClaimAfterIdle(b *testing.B) {
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") == "" {
		b.Skip("requires PostgreSQL")
	}
	const history, batch = 50000, 32
	pending := 20000 + batch*b.N
	db, _ := maintenanceFixture(b, 0, 1, history+pending)
	owner, err := postgres.Connect(b.Context(), db.Options, true)
	if err != nil {
		b.Fatal(err)
	}
	defer owner.Close()
	// 只在独立测试库固定本次 ANALYZE 的结果，确保计时期间不会自动刷新。
	if _, err := owner.ExecContext(b.Context(), "ALTER TABLE deliveries SET (autovacuum_enabled=false)"); err != nil {
		b.Fatal(err)
	}
	if _, err := db.Write.ExecContext(b.Context(), `UPDATE messages SET status='completed' WHERE request_id::int<=?`, history); err != nil {
		b.Fatal(err)
	}
	const seed = `INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,
	    channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
	    SELECT 'd-'||i,'m-'||i,'c-1','Fake','fake',1,?,'{}','hash',3,i,i,i FROM generate_series(?::int,?::int) i`
	if _, err := db.Write.ExecContext(b.Context(), seed, "succeeded", 1, history); err != nil {
		b.Fatal(err)
	}
	if _, err := owner.ExecContext(b.Context(), "ANALYZE messages, deliveries"); err != nil {
		b.Fatal(err)
	}
	if _, err := db.Write.ExecContext(b.Context(), seed, "pending", history+1, history+pending); err != nil {
		b.Fatal(err)
	}

	store := storage.QueueStore{DB: db}
	now := time.UnixMilli(int64(history + pending))
	until := now.Add(time.Minute)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		items, err := store.ClaimDue(b.Context(), "c-1", "worker", batch, now, until)
		if err != nil || len(items) != batch {
			b.Fatalf("claimed %d, want %d: %v", len(items), batch, err)
		}
	}
	b.StopTimer()
	var ready, running int
	if err := db.Read.QueryRow(`SELECT pending_retry_count,
	    (SELECT count(*) FROM delivery_attempts WHERE outcome='running')
	    FROM channel_queue_counts WHERE channel_id='c-1'`).Scan(&ready, &running); err != nil || ready != pending-batch*b.N || running != batch*b.N {
		b.Fatal(ready, running, err)
	}
}

// 每次迭代代表一条过期租约。按管理器的 1000 条上限分批，排除预置数据和校验。
// 固定 -benchtime=1000x 时计时包含首次执行、事务提交和消息汇总。
func BenchmarkLeaseRecovery(b *testing.B) {
	b.Run("Local", func(b *testing.B) { benchmarkLeaseRecovery(b, 0) })
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") != "" {
		b.Run("1ms", func(b *testing.B) { benchmarkLeaseRecovery(b, time.Millisecond) })
	}
}

func benchmarkLeaseRecovery(b *testing.B, rtt time.Duration) {
	db, wire := maintenanceFixture(b, rtt, 8, b.N)
	for _, query := range []string{
		`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms,attempt_count,lease_owner,lease_token,lease_until_ms)
        SELECT id,id,'c-'||(1+cast(request_id AS INTEGER)%8),'Fake','fake',1,'processing','{}','hash',3,1,1,1,1,'old',id,5 FROM messages`,
		`INSERT INTO delivery_attempts(id,delivery_id,attempt_no,lease_token,started_at_ms,outcome,created_at_ms)
        SELECT id||':1',id,1,id,1,'running',1 FROM deliveries`,
	} {
		if _, err := db.Write.Exec(query); err != nil {
			b.Fatal(err)
		}
	}
	store := storage.QueueStore{DB: db}
	now := time.UnixMilli(10)
	backoff := func(int, retrypolicy.Policy) time.Duration { return time.Second }
	var start int64
	if wire != nil {
		start = wire.Total()
	}
	transactions := 0
	b.ReportAllocs()
	b.ResetTimer()
	for done := 0; done < b.N; {
		n, err := store.RecoverExpired(b.Context(), now, 1000, backoff)
		if err != nil || n != min(1000, b.N-done) {
			b.Fatalf("recovered %d at %d: %v", n, done, err)
		}
		done += n
		transactions++
	}
	b.StopTimer()
	if wire != nil {
		b.ReportMetric(float64(wire.Total()-start)/float64(transactions), "rounds/tx")
	}
	var retries, attempts, pending, routed int
	err := db.Read.QueryRow(`SELECT (SELECT count(*) FROM deliveries WHERE status='retry' AND lease_token IS NULL AND available_at_ms=1010),
        (SELECT count(*) FROM delivery_attempts WHERE outcome='abandoned' AND finished_at_ms=10),
        (SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1),
        (SELECT count(*) FROM messages WHERE status='routed' AND updated_at_ms=10)`).Scan(&retries, &attempts, &pending, &routed)
	if err != nil || retries != b.N || attempts != b.N || pending != b.N || routed != b.N {
		b.Fatal(retries, attempts, pending, routed, err)
	}
}
