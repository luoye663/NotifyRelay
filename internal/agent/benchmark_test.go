package agent

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
)

func agentPair(t testing.TB) (*Hub, Options) {
	t.Helper()
	db, err := storage.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	keys, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	hub, err := New(db, nil, nil, keys, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hub.Close)
	reg, err := hub.Change(t.Context(), Change{Action: "node", Node: Node{Name: "demo", GroupID: "default", Capacity: 512, Delivery: true}}, channels.Actor{ID: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(hub)
	t.Cleanup(server.Close)
	return hub, Options{Master: strings.Replace(server.URL, "https://", "wss://", 1) + Path, Client: server.Client(), Dir: t.TempDir(), Code: reg.Code}
}

// 从外层 WSS 建连计时至收到 WELCOME，包含内层 TLS、策略验签和双向认证。
func agentHandshake(t testing.TB, o Options) func() *link {
	t.Helper()
	target, dial, err := o.dialConfig()
	if err != nil {
		t.Fatal(err)
	}
	id, err := loadIdentity(o.Dir, o.Code)
	if err != nil {
		t.Fatal(err)
	}
	pin := b64.EncodeToString(nonce())
	return func() *link {
		ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
		defer stop()
		c, _, err := websocket.Dial(ctx, target, dial)
		if err != nil {
			t.Fatal(err)
		}
		l := newLink(t.Context(), c)
		if err = l.authenticate(ctx, id, false, pin, "v1.0.0"); err != nil {
			l.cancel()
			t.Fatal(err)
		}
		if msg, err := l.read(ctx); err != nil || msg.Kind != pb.Envelope_WELCOME {
			l.cancel()
			t.Fatal("expected welcome", err)
		}
		return l
	}
}

func BenchmarkAgentHandshake(b *testing.B) {
	_, o := agentPair(b)
	connect := agentHandshake(b, o)
	connect().cancel()
	b.ReportAllocs()
	for b.Loop() {
		connect().cancel()
	}
}

// 发送已领取的租约，通过持久连接完成 Fake 投递和回执，不计数据库入队耗时。
func BenchmarkAgentDelivery(b *testing.B) {
	h, o := agentPair(b)
	ctx, cancel := context.WithCancel(b.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, o, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			b.Error(err)
		}
	}()
	ch := queue.Channel{ID: "fake", Enabled: true, ProviderType: "fake", ConfigJSON: `{"mode":"success"}`, AgentGroup: "default", ConfigVersion: 1, TimeoutMS: 5000}
	h.SyncChannels([]queue.Channel{ch})
	start := time.Now()
	for {
		slots := h.Reserve("default", 1, ch.ID, nil)
		if len(slots) == 1 {
			slots[0].Release()
			break
		}
		if time.Since(start) > 5*time.Second {
			b.Fatal("connection timeout")
		}
		time.Sleep(time.Millisecond)
	}
	b.ReportAllocs()
	b.SetParallelism(4)
	b.ResetTimer()
	b.RunParallel(func(p *testing.PB) {
		for p.Next() {
			slots := h.Reserve("default", 1, ch.ID, nil)
			if len(slots) != 1 {
				b.Error("no capacity")
				return
			}
			s := slots[0]
			d := queue.ClaimedDelivery{ID: rand.Text(), LeaseToken: rand.Text(), PayloadJSON: `{"body":"test"}`, LeaseUntil: time.Now().Add(10 * time.Second)}
			result, _, ok := s.Send(ctx, ch, d)
			s.Commit(queue.Completion{LeaseToken: d.LeaseToken})
			s.Release()
			if !ok || !result.Success {
				b.Error(result)
				return
			}
		}
	})
	b.StopTimer()
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "deliveries/s")
}

// 固定 16 个组，每组 16 台节点。一次预留和归还 32 个执行名额。
func BenchmarkAgentReserve(b *testing.B) {
	h := &Hub{peers: map[string]*peer{}}
	for i := range 256 {
		id := strconv.Itoa(i)
		n := Node{ID: id, GroupID: strconv.Itoa(i / 16), Delivery: true, Capacity: 16, Priority: i % 2}
		h.peers[id] = &peer{node: n, link: &link{Context: b.Context()}, ready: true}
	}
	b.ReportAllocs()
	for b.Loop() {
		slots := h.Reserve("4", 32, "channel", nil)
		if len(slots) != 32 {
			b.Fatal(len(slots))
		}
		for _, s := range slots {
			s.Release()
		}
	}
}

// 用同一份下发配置并发发送。Webhook 组通过本机 HTTP 服务核对实际请求和凭据。
func BenchmarkAgentSender(b *testing.B) {
	for _, name := range []string{"Fake", "Webhook"} {
		b.Run(name, func(b *testing.B) {
			ctx, cancel := context.WithCancel(b.Context())
			defer cancel()
			l := &link{Context: ctx, cancel: cancel, control: make(chan *pb.Envelope, 2), data: make(chan *pb.Envelope, 2)}
			cache := newCache(l)
			prov := &providerCache{}
			conf := &pb.ChannelConfig{ChannelId: "c", Version: 1, Provider: "fake", Config: []byte(`{"mode":"success"}`)}
			var requests atomic.Int64
			if name == "Webhook" {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, e := io.Copy(io.Discard, r.Body)
					if e != nil || r.Header.Get("Authorization") != "Bearer sample" || r.URL.Path != "/test" {
						b.Error("unexpected HTTP request")
					}
					requests.Add(1)
					w.WriteHeader(http.StatusAccepted)
				}))
				defer srv.Close()
				conf.Provider = "generic_webhook"
				conf.Config = []byte(testWebhookConfig)
				conf.Secrets = map[string]string{"url": srv.URL + "/test", "bearer_token": "sample"}
			}
			if !cache.update(&pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG, Generation: 1, Channel: conf}) {
				b.Fatal("missing config")
			}
			<-l.control
			m := &pb.Envelope{Id: "run", Task: &pb.Task{ChannelId: "c", ConfigVersion: 1, TimeoutMs: 2000, DeadlineMs: time.Now().Add(5 * time.Minute).UnixMilli(), PrivateTargets: true, Payload: []byte(`{"body":"{}"}`)}}
			b.ReportAllocs()
			b.SetParallelism(4)
			b.ResetTimer()
			b.RunParallel(func(it *testing.PB) {
				for it.Next() {
					if r := cache.run(prov, m); !r.Success || (name == "Webhook" && r.Status != http.StatusAccepted) {
						b.Errorf("send: %v", r)
						return
					}
				}
			})
			b.StopTimer()
			if name == "Webhook" && requests.Load() != int64(b.N) {
				b.Fatal("wrong request count")
			}
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "deliveries/s")
		})
	}
}
