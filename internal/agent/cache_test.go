package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
)

func testLink(t *testing.T, n int) *link {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	return &link{Context: ctx, cancel: cancel, control: make(chan *pb.Envelope, n), data: make(chan *pb.Envelope, n)}
}

func TestConfigCacheExpiryLRUAndRefill(t *testing.T) {
	l := testLink(t, cacheLimit+20)
	cache := newCache(l)
	config := func(id string, v int64, generation uint64) {
		t.Helper()
		if !cache.update(&pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG, Generation: generation, Channel: &pb.ChannelConfig{ChannelId: id, Version: v, Provider: "fake"}}) {
			t.Fatal("config rejected")
		}
	}
	config("one", 1, 1)
	ctx, cancel := context.WithTimeout(l, 2*time.Second)
	defer cancel()
	m := &pb.Envelope{Id: "lease", Task: &pb.Task{ChannelId: "one", ConfigVersion: 1}}
	first := cache.get(ctx, m)
	config("one", 2, 2)
	cache.update(&pb.Envelope{Kind: pb.Envelope_CHANNEL_INVALIDATE, Id: "one", Generation: 1})
	current := cache.get(ctx, m)
	if first.config.Version != 1 || current.config.Version != 2 {
		t.Fatal("stale invalidation removed current config")
	}
	cache.mu.Lock()
	cache.expire(current.last.Add(cacheTTL))
	cache.mu.Unlock()
	if drop := <-l.data; drop.Id != "one" || drop.Generation != 2 {
		t.Fatal("missing expiration")
	}
	<-l.control
	<-l.control
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			e := cache.get(ctx, m)
			if e == nil || e.config.Version != 3 {
				t.Error("refill failed")
			}
		})
	}
	select {
	case req := <-l.control:
		if req.Id != "lease" || req.Kind != pb.Envelope_CHANNEL_CONFIG_MISS {
			t.Fatal("missing lease")
		}
	case <-ctx.Done():
		t.Fatal("blocked")
	}
	config("one", 3, 3)
	wg.Wait()
	if ack := <-l.control; ack.Kind != pb.Envelope_CHANNEL_CONFIG_ACK || len(l.control) != 0 {
		t.Fatal("more than one refill")
	}
	for i := range cacheLimit {
		config(fmt.Sprint(i), 1, uint64(i+4))
	}
	if drop := <-l.data; drop.Id != "one" || drop.Generation != 3 {
		t.Fatal("incorrect LRU eviction")
	}
}

func TestConcurrentCredentialDispatchAndRotation(t *testing.T) {
	l := testLink(t, 128)
	p := &peer{link: l, node: Node{ID: "node", GroupID: "g", Delivery: true}, results: map[string]*pendingTask{}, sent: map[string]sentConfig{}}
	keys, _ := secrets.NewManager(make([]byte, 32))
	hub := &Hub{keys: keys, peers: map[string]*peer{"node": p}}
	hub.metrics = newCacheMetrics(nil, hub)
	ch := queue.Channel{ID: "webhook", AgentGroup: "g", ConfigVersion: 1, Enabled: true, ProviderType: "generic_webhook"}
	rotate := func(password string) {
		sealed, e := keys.Encrypt(map[string]string{"token": password}, secrets.ChannelAAD(ch.ID, ch.ProviderType))
		if e != nil {
			t.Fatal(e)
		}
		ch.CipherVersion, ch.Nonce, ch.Ciphertext = sealed.Version, sealed.Nonce, sealed.Ciphertext
		hub.SyncChannels([]queue.Channel{ch})
	}
	rotate("first")
	for i := range 32 {
		lease := fmt.Sprint(i)
		p.results[lease] = &pendingTask{channel: ch.ID, delivery: queue.ClaimedDelivery{LeaseToken: lease, LeaseUntil: time.Now().Add(time.Minute)}}
	}
	var wg sync.WaitGroup
	for _, job := range p.results {
		wg.Go(func() {
			if err := hub.dispatchTask(p, job, &pb.Task{}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(l.data) != 33 {
		t.Fatal("duplicate configuration")
	}
	if msg := <-l.data; msg.Channel.GetSecrets()["token"] != "first" {
		t.Fatal("config must precede tasks")
	}
	for range 32 {
		if msg := <-l.data; msg.Channel != nil || msg.Task.GetConfigVersion() != 1 {
			t.Fatal("task must only carry reference")
		}
	}
	hub.cacheEvent(p, &pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG_ACK, Id: ch.ID, Generation: 1})
	if p.cached.Load() != 1 {
		t.Fatal("missing cache acknowledgment")
	}
	ch.ConfigVersion++
	rotate("second")
	if msg := <-l.data; msg.Kind != pb.Envelope_CHANNEL_INVALIDATE || p.cached.Load() != 0 {
		t.Fatal("missing old config invalidation")
	}
	if err := hub.dispatchTask(p, p.results["0"], &pb.Task{}); err != nil {
		t.Fatal(err)
	}
	if msg := <-l.data; msg.Channel.GetSecrets()["token"] != "second" {
		t.Fatal("credential not updated")
	}
	<-l.data
	// 模拟 SyncChannels 已替换全局快照，尚未拿到节点发送锁，分发先发现旧版本。
	hub.cacheEvent(p, &pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG_ACK, Id: ch.ID, Generation: 2})
	ch.ConfigVersion++
	hub.channels[ch.ID] = ch
	if err := hub.dispatchTask(p, p.results["0"], &pb.Task{}); err != nil {
		t.Fatal(err)
	}
	if (<-l.data).Kind != pb.Envelope_CHANNEL_INVALIDATE || (<-l.data).Channel.GetVersion() != 3 || (<-l.data).Task.GetConfigVersion() != 3 || p.cached.Load() != 0 {
		t.Fatal("incorrect rotation order or cache count")
	}
	ch.AgentGroup = "other"
	hub.SyncChannels([]queue.Channel{ch})
	if msg := <-l.data; msg.Kind != pb.Envelope_CHANNEL_INVALIDATE {
		t.Fatal("old group kept access")
	}
	if !hub.cacheEvent(p, &pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG_MISS, Id: "0"}) || len(l.data) != 0 {
		t.Fatal("unauthorized refill or lost session")
	}
	if reject := <-l.control; reject.Kind != pb.Envelope_CHANNEL_CONFIG_REJECT || reject.Id != "0" {
		t.Fatal("missing rejection")
	}
}

func TestRefillRejectionAndWebhookUnauthorized(t *testing.T) {
	l := testLink(t, 8)
	cache := newCache(l)
	var calls atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer expired" {
			t.Error("missing token")
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer sink.Close()
	results := make(chan *pb.Result, 1)
	start := func(lease string) {
		task := &pb.Task{ChannelId: "hook", ConfigVersion: 1, TimeoutMs: 2000, DeadlineMs: time.Now().Add(5 * time.Second).UnixMilli(), PrivateTargets: true, Payload: []byte(`{"body":"{}"}`)}
		go func() { results <- cache.run(&providerCache{}, &pb.Envelope{Id: lease, Task: task}) }()
		select {
		case req := <-l.control:
			if req.Kind != pb.Envelope_CHANNEL_CONFIG_MISS || req.Id != lease {
				t.Fatal("incorrect lease for refill")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no refill request")
		}
	}
	start("revoked")
	cache.update(&pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG_REJECT, Id: "revoked"})
	if r := <-results; r.Code != "CONFIG_UNAVAILABLE" || calls.Load() != 0 {
		t.Fatal("revoked lease reached platform")
	}
	start("valid")
	cfg := &pb.ChannelConfig{ChannelId: "hook", Version: 2, Provider: "generic_webhook", Secrets: map[string]string{"url": sink.URL, "bearer_token": "expired"}, Config: []byte(testWebhookConfig)}
	if !cache.update(&pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG, Channel: cfg, Generation: 1}) {
		t.Fatal("refill rejected")
	}
	if r := <-results; r.Status != 401 || r.Success || calls.Load() != 1 {
		t.Fatalf("unexpected webhook result %+v, calls %d", r, calls.Load())
	}
	if len(l.data) != 1 || (<-l.data).Kind != pb.Envelope_CHANNEL_INVALIDATE {
		t.Fatal("expired credentials retained")
	}
}
