package queue_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/fake"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

// 固定积压量，排除 HTTP 接收和模板渲染，单独测量队列从领取到提交的开销。
func BenchmarkFakeBacklog(b *testing.B) {
	db, err := sqlite.Open(b.Context(), b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	registry := providers.NewRegistry()
	if err := registry.Register(fake.New()); err != nil {
		b.Fatal(err)
	}
	if _, err = db.Write.Exec(`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES('fake','fake','fake',1,'{"mode":"success","delay_ms":0}',10000,10000,32,1000,3,1,1)`); err != nil {
		b.Fatal(err)
	}
	if _, err = db.Write.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?)
 INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
 SELECT printf('%026d',n),n,'load','routed',1,1,1 FROM seq`, b.N); err != nil {
		b.Fatal(err)
	}
	if _, err = db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
 SELECT id,id,'fake','fake','fake',1,'pending','{"body":"load"}','hash',3,1,1,1 FROM messages`); err != nil {
		b.Fatal(err)
	}
	m := queue.NewManager(sqlite.QueueStore{DB: db}, registry, nil, clock.System{}, ids.NewULIDGenerator(), slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	done := make(chan struct{})
	count := 0
	m.SetOnCompleted(func(c queue.Completion) {
		count++
		if count == b.N {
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
	var n int
	if err := db.Read.QueryRow("SELECT count(*) FROM deliveries WHERE status='succeeded'").Scan(&n); err != nil || n != b.N {
		b.Fatalf("succeeded=%d err=%v", n, err)
	}
}
