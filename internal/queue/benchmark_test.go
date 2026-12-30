package queue_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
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
	benchmarkFakeBacklog(b, 1, 32, false)
}

func BenchmarkFakeBacklogEightChannels(b *testing.B) {
	benchmarkFakeBacklog(b, 8, 32, false)
}

// 分别控制统计信息、总并发和单通道批量大小，避免把八倍并发的收益归因于通道数。
func BenchmarkPostgresQueueControls(b *testing.B) {
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") == "" {
		b.Skip("requires PostgreSQL")
	}
	b.Run("Analyzed", func(b *testing.B) { benchmarkFakeBacklog(b, 1, 32, true) })
	b.Run("EightByFour", func(b *testing.B) { benchmarkFakeBacklog(b, 8, 4, false) })
	b.Run("OneBy64", func(b *testing.B) { benchmarkFakeBacklog(b, 1, 64, false) })
}

func benchmarkFakeBacklog(b *testing.B, channels, concurrency int, analyze bool) {
	db, err := storage.OpenWith(b.Context(), b.TempDir(), testdb.Options(b))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	registry := providers.NewRegistry()
	if err := registry.Register(fake.New()); err != nil {
		b.Fatal(err)
	}
	for i := range channels {
		if _, err = db.Write.Exec(`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES(?,'fake','fake',1,'{"mode":"success","delay_ms":0}',10000,10000,?,1000,3,1,1)`, fmt.Sprintf("fake-%d", i), concurrency); err != nil {
			b.Fatal(err)
		}
	}
	idExpr := "printf('%026d',n)"
	if db.Postgres() {
		idExpr = "lpad(n::text,26,'0')"
	}
	if _, err = db.Write.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?)
 INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
 SELECT `+idExpr+`,n,'load','routed',1,1,1 FROM seq`, b.N); err != nil {
		b.Fatal(err)
	}
	if _, err = db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
 SELECT id,id,'fake-' || (cast(request_id as integer) % ?),'fake','fake',1,'pending','{"body":"load"}','hash',3,1,1,1 FROM messages`, channels); err != nil {
		b.Fatal(err)
	}
	if analyze {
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
	m := queue.NewManager(storage.QueueStore{DB: db}, registry, nil, clock.System{}, ids.NewULIDGenerator(), slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	done := make(chan struct{})
	var count atomic.Int64
	m.SetOnCompleted(func(c queue.Completion) {
		if count.Add(1) == int64(b.N) {
			close(done)
		}
	})
	b.ReportAllocs()
	b.ResetTimer()
	if err := m.Start(b.Context()); err != nil {
		b.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Minute):
		b.Error("queue drain timed out")
	}
	if err := m.Close(context.Background()); err != nil {
		b.Fatal(err)
	}
	b.StopTimer()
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
