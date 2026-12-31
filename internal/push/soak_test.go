package push

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/testdb"
	"google.golang.org/protobuf/proto"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
)

func startServer(t *testing.T, db *storage.Database, keys *secrets.Manager) (*Service, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	service := New(db, keys, Options{Enabled: true, PublicAddr: ln.Addr().String(), MaxConnections: 2000}, observability.NewMetrics().Registry, slog.Default())
	if err := service.loadIdentity(t.Context(), time.Now()); err != nil {
		ln.Close()
		t.Fatal(err)
	}
	run := service.startRun()
	service.listener.run = run
	service.listener.tcp = run.start(ln, false)
	stop := sync.OnceFunc(service.Close)
	t.Cleanup(stop)
	return service, stop
}

// 真正终止外层 HTTPS 的反向代理，转发到独立的 WS 端口。
func startWSSProxy(t *testing.T, s *Service, inner bool) *httptest.Server {
	t.Helper()
	s.cfg.WSBind = "127.0.0.1:0"
	routes := Routes{Mode: "auto", Address: s.cfg.PublicAddr, WSSURL: "wss://localhost" + wire.WSPath, InnerTLS: inner, MaxHeartbeat: 60}
	commit, err := s.PrepareRoutes(true, routes)
	if err != nil {
		t.Fatal(err)
	}
	commit(true)
	target := &url.URL{Scheme: "http", Host: s.listener.ws.Addr().String()}
	proxy := httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(target))
	t.Cleanup(proxy.Close)
	routes.WSSURL = strings.Replace(proxy.URL, "https://", "wss://", 1) + wire.WSPath
	commit, err = s.PrepareRoutes(true, routes)
	if err != nil {
		t.Fatal(err)
	}
	commit(true)
	return proxy
}

func soakDialer(t *testing.T, s *Service, transport string) func(wire.Credential, []byte) *wire.Client {
	t.Helper()
	switch transport {
	case "", "tcp":
		return func(cred wire.Credential, salt []byte) *wire.Client { return connect(t, cred, salt) }
	case "wss", "inner":
		proxy := startWSSProxy(t, s, transport == "inner")
		return func(cred wire.Credential, salt []byte) *wire.Client {
			t.Helper()
			cred.WSSURL, cred.InnerTLS = s.routes.WSSURL, s.routes.InnerTLS
			c, err := wire.DialWSS(t.Context(), cred, salt, &pb.Auth{Name: "test", Os: "Android", Version: "1", Network: "wifi", HeartbeatSeconds: 60}, proxy.Client())
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
	default:
		t.Fatalf("unknown transport %q", transport)
		return nil
	}
}

func fixture(t *testing.T, n int) (*storage.Database, *secrets.Manager) {
	t.Helper()
	db, err := storage.OpenWith(t.Context(), t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	keys, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	err = storage.WithTx(t.Context(), db.Write, func(tx *sql.Tx) error {
		for i := range n {
			name := fmt.Sprintf("ch-%d", i)
			if _, err := tx.Exec(`INSERT INTO channels(id,name,provider_type,enabled,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES(?,?,'notifyrelay',0,100,100,1,1)`, name, name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, keys
}

func enqueue(db *storage.Database, channel string) error {
	body := `{"title":"监控","body":"服务运行正常","action":{"kind":0}}`
	hash := sha256.Sum256([]byte(body))
	return (storage.ChannelStore{DB: db}).CreateTest(context.Background(), channels.TestEntry{MessageID: rand.Text(), DeliveryID: rand.Text(), ChannelID: channel, ChannelName: channel, ProviderType: "notifyrelay", ConfigVersion: 1, MaxAttempts: 3, RequestID: rand.Text(), PayloadJSON: body, PayloadHash: hex.EncodeToString(hash[:]), CreatedAt: time.Now()}, channels.Audit{ID: rand.Text(), CreatedAt: time.Now()})
}

func startQueue(t *testing.T, db *storage.Database, keys *secrets.Manager, s *Service) *queue.Manager {
	t.Helper()
	q := queue.NewManager(storage.QueueStore{DB: db}, builtin.MustRegistry(), keys, clock.System{}, ids.NewULIDGenerator(), slog.Default(), nil)
	q.SetOnCompleted(func(item queue.Completion) { s.Wake(item.ChannelID) })
	if err := q.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := q.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return q
}

func invite(t *testing.T, s *Service, channel string) (wire.Credential, []byte) {
	t.Helper()
	qr, err := s.Pair(t.Context(), channel, channels.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	seed, _ := encoding.DecodeString(qr.Secret)
	salt := make([]byte, 32)
	rand.Read(salt)
	return wire.Credential{ServerSPKI: qr.ServerSPKI, DeviceID: qr.DeviceID, Address: qr.Address, Key: wire.DeviceKey(seed, salt)}, salt
}

func connect(t *testing.T, cred wire.Credential, salt []byte) *wire.Client {
	t.Helper()
	c, err := wire.Dial(t.Context(), cred, salt, &pb.Auth{Name: "test", Os: "Android", Version: "1", Network: "wifi", HeartbeatSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// 只测接入事务、队列和设备端。模板渲染在接入事务前完成，压测固定同一份小消息。
func prepareLoad(t *testing.T, db *storage.Database) {
	t.Helper()
	if err := (storage.TemplateStore{DB: db}).Seed(t.Context(), templates.DefaultTemplates(time.Now())); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`INSERT INTO api_tokens(id,name,token_prefix,token_hash,created_at_ms,updated_at_ms) VALUES('load','load','load',?,1,1)`, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`UPDATE channels SET enabled=1,max_concurrency=4`); err != nil {
		t.Fatal(err)
	}
}

func loadBatch(t *testing.T, db *storage.Database, ids []string) {
	t.Helper()
	now := time.Now()
	body := `{"title":"监控","body":"服务运行正常","action":{"kind":0}}`
	hash := sha256.Sum256([]byte(body))
	cmd := ingest.PreparedCommand{Auth: auth.TokenMetadata{ID: "load", Name: "load"}}
	for _, id := range ids {
		target := routing.Target{ChannelID: id, Channel: routing.ChannelSnapshot{Name: id, ProviderType: "notifyrelay", ConfigVersion: 1}, TemplateID: "builtin.notifyrelay.text", Template: routing.TemplateSnapshot{Version: 1}}
		input := ingest.Normalized{Created: now, Scheduled: now, MessageInput: ingest.MessageInput{Content: "服务运行正常", Level: "info", ContentFormat: "text"}}
		cmd.Messages = append(cmd.Messages, ingest.PreparedMessage{ID: rand.Text(), RequestID: rand.Text(), Status: "routed", Input: input,
			Deliveries: []ingest.Delivery{{ID: rand.Text(), Target: target, PayloadJSON: body, PayloadHash: hex.EncodeToString(hash[:]), MaxAttempts: 3}}})
	}
	result := (storage.IngestStore{DB: db}).Persist(t.Context(), []ingest.PreparedCommand{cmd})[0]
	if result.Err != nil || len(result.Messages) != len(ids) {
		t.Fatalf("persist: %v messages=%d", result.Err, len(result.Messages))
	}
}

// 只在显式压测时运行，使用隔离临时库、真实 TCP、队列和两端的 Protobuf 实现。
func TestSoak(t *testing.T) {
	mode := os.Getenv("NOTIFYRELAY_PUSH_SOAK")
	if mode == "" || mode == "heartbeat" {
		t.Skip("opt-in native TCP load test")
	}
	n, total, duration := 1000, 30000, 30*time.Minute
	if mode == "batch" {
		duration = 5 * time.Minute
	}
	if mode == "smoke" {
		n, total, duration = 12, 120, 3*time.Second
	}
	db, keys := fixture(t, n)
	s, stop := startServer(t, db, keys)
	transport := os.Getenv("NOTIFYRELAY_PUSH_TRANSPORT")
	dial := soakDialer(t, s, transport)
	creds := make([]wire.Credential, n)
	clients := make([]*wire.Client, n)
	for i := range n {
		if i > 0 && i%48 == 0 {
			time.Sleep(time.Second)
		}
		cred, salt := invite(t, s, fmt.Sprintf("ch-%d", i))
		creds[i] = cred
		clients[i] = dial(cred, salt)
	}
	if mode != "single" {
		prepareLoad(t, db)
	}
	q := startQueue(t, db, keys, s)
	var got, heartbeats atomic.Int64
	var wg sync.WaitGroup
	var confirmed atomic.Int64
	latencies := make(chan int, total)
	writes := make(map[*wire.Client]*sync.Mutex, n)
	for _, c := range clients {
		writes[c] = new(sync.Mutex)
	}
	run := func(c *wire.Client) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pending := map[uint64]int64{}
			write := writes[c]
			for {
				f, err := c.In.Read(c, wire.MaxBody)
				if err != nil {
					return
				}
				switch f.Type {
				case wire.Ping:
					write.Lock()
					err = c.Out.Write(c, wire.Pong, nil)
					write.Unlock()
				case wire.Push:
					var p pb.Push
					if err = proto.Unmarshal(f.Body, &p); err == nil {
						got.Add(1)
						write.Lock()
						err = c.Out.Write(c, wire.Ack, &pb.Receipt{DeliveryIds: []string{p.DeliveryId}})
						pending[c.Out.Seq] = p.EnqueuedAt
						write.Unlock()
					}
				case wire.ReceiptOK:
					var receipt pb.ReceiptOk
					if err = proto.Unmarshal(f.Body, &receipt); err == nil {
						at, ok := pending[receipt.RequestSequence]
						if !ok {
							t.Error("unmatched RECEIPT_OK")
							return
						}
						delete(pending, receipt.RequestSequence)
						if confirmed.Add(1) <= int64(total) {
							latencies <- int(time.Now().UnixMilli() - at)
						}
					}
				case wire.Pong:
					heartbeats.Add(1)
				case wire.Disconnect:
					return
				}
				if err != nil {
					t.Errorf("frame: %v", err)
					return
				}
			}
		}()
	}
	for _, c := range clients {
		run(c)
	}
	start := time.Now()
	// 一个协程集中发送错峰心跳。发送期间避免和客户端 ACK 并发写。
	report := func() {
		s.mu.RLock()
		online := len(s.live)
		s.mu.RUnlock()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		fds, _ := os.ReadDir("/proc/self/fd")
		t.Logf("elapsed=%s online=%d pushes=%d pongs=%d heap_mib=%.2f goroutines=%d fd=%d", time.Since(start).Round(time.Second), online, got.Load(), heartbeats.Load(), float64(ms.HeapAlloc)/(1<<20), runtime.NumGoroutine(), len(fds))
		if online != n {
			// 长测失败时取一个掉线样本，区分回执超时、心跳超时和传输故障。
			for i, cred := range creds {
				if s.find(fmt.Sprintf("ch-%d", i)) != nil {
					continue
				}
				if events := s.events.forDevice(cred.DeviceID); len(events) > 0 {
					last := events[0]
					t.Logf("ch-%d stage=%s result=%s duration_ms=%d", i, last.Stage, last.Result, last.Duration)
					break
				}
			}
			t.Fatalf("lost %d sessions", n-online)
		}
	}
	report()
	width := 20
	if mode == "single" {
		width = 1
	}
	for i := 0; i < total; i += width {
		ids := make([]string, width)
		for j := range ids {
			ids[j] = fmt.Sprintf("ch-%d", (i+j)%n)
		}
		if width == 1 {
			if err := enqueue(db, ids[0]); err != nil {
				t.Fatal(err)
			}
		} else {
			loadBatch(t, db, ids)
		}
		q.Wake(ids...)
		time.Sleep(time.Until(start.Add(time.Duration(i+width) * 10 * time.Millisecond)))
		if (i+width)%6000 == 0 {
			report()
		}
	}
	elapsed := time.Since(start)
	t.Logf("input elapsed=%v rate=%.2f/s", elapsed, float64(total)/elapsed.Seconds())
	if mode != "smoke" && mode != "single" && elapsed > 301*time.Second {
		t.Error("input rate below target")
	}
	var count int
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); {
		if err := db.Read.QueryRow("SELECT count(*) FROM push_inbox WHERE ack_ms IS NOT NULL").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == total && confirmed.Load() == int64(total) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if count != total || int(got.Load()) != total || int(confirmed.Load()) != total {
		t.Fatalf("delivered=%d committed=%d confirmed=%d expected=%d", got.Load(), count, confirmed.Load(), total)
	}
	rows, err := db.Read.Query("SELECT ack_ms-enqueued_ms FROM push_inbox")
	if err != nil {
		t.Fatal(err)
	}
	var times []int
	for rows.Next() {
		var ms int
		if err := rows.Scan(&ms); err != nil {
			t.Fatal(err)
		}
		times = append(times, ms)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	slices.Sort(times)
	t.Logf("acked=%d p50=%dms p95=%dms p99=%dms max=%dms", count, times[total/2], times[total*95/100], times[total*99/100], times[total-1])
	if times[total*95/100] > 1000 {
		t.Error("ACK latency above target")
	}
	for i := range times {
		times[i] = <-latencies
	}
	slices.Sort(times)
	t.Logf("receipt_ok=%d p50=%dms p95=%dms p99=%dms max=%dms", count, times[total/2], times[total*95/100], times[total*99/100], times[total-1])
	heartbeatStart := time.Now()
	for i := 0; time.Since(start) < duration; i++ {
		c := clients[i%n]
		writes[c].Lock()
		err := c.Out.Write(c, wire.Ping, nil)
		writes[c].Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if i%n == 0 {
			report()
		}
		time.Sleep(min(time.Until(start.Add(duration)), time.Until(heartbeatStart.Add(time.Minute*time.Duration(i+1)/time.Duration(n)))))
	}
	report()
	for _, c := range clients {
		c.Close()
	}
	wg.Wait()
	startReconn := time.Now()
	for i, cred := range creds {
		if i > 0 && i%48 == 0 {
			time.Sleep(time.Second)
		}
		clients[i] = dial(cred, nil)
	}
	report()
	t.Logf("restored=%d elapsed=%s", n, time.Since(startReconn))
	for _, c := range clients {
		c.Close()
	}
	stop()
	if len(s.live) != 0 {
		t.Fatalf("sessions remaining after shutdown: %d", len(s.live))
	}
	fds, _ := os.ReadDir("/proc/self/fd")
	t.Logf("stopped goroutines=%d fd=%d", runtime.NumGoroutine(), len(fds))
}

// 使用真实时间验证空闲连接只收到一次兜底心跳，常规测试不必等待两分半钟。
func TestHeartbeatTimeout(t *testing.T) {
	if os.Getenv("NOTIFYRELAY_PUSH_SOAK") != "heartbeat" {
		t.Skip("opt-in idle timeout test")
	}
	for _, mode := range []string{"tcp", "wss", "inner"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			db, keys := fixture(t, 1)
			s, _ := startServer(t, db, keys)
			c := soakDialer(t, s, mode)(invite(t, s, "ch-0"))
			defer c.Close()
			receive(t, c, wire.SyncEnd, nil)
			checkHeartbeatTimeout(t, c)
		})
	}
}

func checkHeartbeatTimeout(t *testing.T, c *wire.Client) {
	start := time.Now()
	if err := c.SetReadDeadline(start.Add(160 * time.Second)); err != nil {
		t.Fatal(err)
	}
	f, err := c.In.Read(c, wire.ControlMax)
	probe := time.Since(start)
	if err != nil || f.Type != wire.Ping || probe < 119*time.Second || probe > 125*time.Second {
		t.Fatalf("expected idle ping at 120s: %v %v", probe, err)
	}
	f, err = c.In.Read(c, wire.ControlMax)
	var reason pb.Disconnect
	if err != nil || f.Type != wire.Disconnect || proto.Unmarshal(f.Body, &reason) != nil || reason.Reason != "timeout" || time.Since(start) < 149*time.Second {
		t.Fatalf("expected timeout at 150s: %v %v", time.Since(start), err)
	}
	t.Logf("probe=%s disconnected=%s", probe, time.Since(start))
}
