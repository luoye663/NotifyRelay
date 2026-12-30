package push

import (
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
	"github.com/prometheus/client_golang/prometheus"
)

func receiptFixture(b testing.TB, total int) *Service {
	b.Helper()
	db, err := storage.OpenWith(b.Context(), b.TempDir(), testdb.Options(b))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { db.Close() })
	now := time.Now().UnixMilli()
	for _, step := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO channels(id,name,provider_type,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('fake','Fake','fake',1000,1000,1,1)`, nil},
		{`WITH RECURSIVE seq(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM seq WHERE n+1<?)
            INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
            SELECT 'm'||n,n,'load','completed',1,1,1 FROM seq`, []any{total}},
		{`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
            SELECT id,id,'fake','fake','fake',1,'succeeded','{}','hash',3,1,1,1 FROM messages`, nil},
		{`INSERT INTO push_targets(delivery_id,device_id) SELECT id,'dev'||(cast(request_id AS INTEGER)%4) FROM messages`, nil},
		{`INSERT INTO push_inbox(delivery_id,device_id,enqueued_ms,expires_ms) SELECT delivery_id,device_id,?,? FROM push_targets`, []any{now, now + 3600000}},
	} {
		if _, err = db.Write.Exec(step.query, step.args...); err != nil {
			b.Fatal(err)
		}
	}
	return New(db, nil, Options{}, prometheus.NewRegistry(), slog.Default())
}

// 每轮四台设备各提交一个窗口的首次回执，排除握手和派发耗时。
func BenchmarkPushReceipt(b *testing.B) {
	const devices = 4
	total := devices * window * b.N
	svc := receiptFixture(b, total)
	group := make([]receipt, devices)
	for i := range group {
		id := fmt.Sprintf("dev%d", i)
		client := &session{channel: id, device: id, receipts: make(chan receiptResult, 1)}
		svc.live[id] = client
		group[i] = receipt{c: client, ids: make([]string, window), sent: ^uint32(0)}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		for j, r := range group {
			for k := range r.ids {
				r.ids[k] = fmt.Sprintf("m%d", (i*window+k)*devices+j)
			}
		}
		svc.persist(b.Context(), group)
		for _, r := range group {
			if result := <-r.c.receipts; result.err != nil {
				b.Fatal(result.err)
			}
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(total)/b.Elapsed().Seconds(), "ack/s")
	var count int
	if err := svc.db.Read.QueryRow("SELECT count(*) FROM push_inbox WHERE ack_ms IS NOT NULL").Scan(&count); err != nil || count != total {
		b.Fatal(count, err)
	}
}

// 一个批次里包含越权窗口、未发送的 ID、有效 ACK 和依赖此前 ACK 的已读。
func TestReceiptBatchIsolation(t *testing.T) {
	s := receiptFixture(t, 5)
	a := &session{channel: "a", device: "dev0", receipts: make(chan receiptResult, 3)}
	b := &session{channel: "b", device: "dev1", receipts: make(chan receiptResult, 2)}
	s.live[a.channel], s.live[b.channel] = a, b
	s.persist(t.Context(), []receipt{
		{c: a, ids: []string{"m0", "m1"}, sent: 3},
		{c: a, ids: []string{"m0"}, read: true},
		{c: b, ids: []string{"m1"}, sent: 1},
		{c: b, ids: []string{"m1"}, read: true},
		{c: a, ids: []string{"m4"}, sent: 1},
	})
	for _, r := range []receiptResult{<-a.receipts, <-a.receipts} {
		if r.err != wire.ErrFrame {
			t.Fatal("invalid receipt accepted", r)
		}
	}
	for _, r := range []receiptResult{<-b.receipts, <-b.receipts, <-a.receipts} {
		if r.err != nil {
			t.Fatal(r.err)
		}
	}
	for id, want := range map[string]int{"m0": 0, "m1": 2, "m2": 0, "m3": 0, "m4": 1} {
		var got int
		if err := s.db.Read.QueryRow(`SELECT CASE WHEN ack_ms IS NULL THEN 0 WHEN read_ms IS NULL THEN 1 ELSE 2 END FROM push_inbox WHERE delivery_id=?`, id).Scan(&got); err != nil || got != want {
			t.Fatalf("%s state=%d want %d err=%v", id, got, want, err)
		}
	}
}
