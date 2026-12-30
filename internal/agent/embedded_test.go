package agent

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
	"github.com/prometheus/client_golang/prometheus"
)

func TestEmbeddedPortRollbackAndRestart(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	listen := func() net.Listener {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		return l
	}
	tcp, ws := listen(), listen()
	defer ws.Close()
	addr := tcp.Addr().String()
	tcp.Close()
	keys, _ := secrets.NewManager(make([]byte, 32))
	devices := push.New(db, keys, push.Options{Bind: addr, WSBind: ws.Addr().String(), MaxConnections: 4}, prometheus.NewRegistry(), slog.Default())
	devices.StartMaster(true)
	defer devices.Close()
	start := func() *Hub {
		h, e := New(db, devices, nil, keys, nil)
		if e != nil {
			t.Fatal(e)
		}
		if e = h.StartEmbedded(ctx); e != nil {
			t.Fatal(e)
		}
		return h
	}
	h := start()
	defer h.Close()
	actor := channels.Actor{ID: "admin"}
	if len(h.Reserve("default", 1, "ch", nil)) != 0 {
		t.Fatal("enabled on installation")
	}
	n := Node{Name: "local", GroupID: "default", Capacity: 1, Delivery: true, Push: true, Address: addr, Enabled: true}
	if _, err = h.Change(ctx, Change{Action: "embedded", Node: n}, actor); err != nil {
		t.Fatal(err)
	}
	if _, err = h.Change(ctx, Change{Action: "register", ID: embeddedID}, actor); err == nil {
		t.Fatal("issued code")
	}
	n.WSSURL = "wss://example.org/v2/push"
	if _, err = h.Change(ctx, Change{Action: "embedded", Node: n}, actor); !errors.Is(err, push.ErrListen) {
		t.Fatal(err)
	}
	verify := func(h *Hub) string {
		v, e := h.Overview(ctx)
		if e != nil || len(v.Nodes) != 1 || v.Nodes[0].WSSURL != "" || !v.Nodes[0].Online || v.Nodes[0].Fingerprint == "" || v.Nodes[0].Transport != "embedded" {
			t.Fatalf("%+v %v", v, e)
		}
		c, e := net.Dial("tcp", addr)
		if e != nil {
			t.Fatal(e)
		}
		c.Close()
		return v.Nodes[0].Fingerprint
	}
	pin := verify(h)
	h.Close()
	reboot := start()
	defer reboot.Close()
	if pin != verify(reboot) {
		t.Fatal("lost push identity")
	}
}

func TestEmbeddedUpdateDrainsStartedCallsAndRejectsOldReservations(t *testing.T) {
	ctx := t.Context()
	entered, release := make(chan struct{}, 1), make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		w.WriteHeader(http.StatusAccepted)
	}))
	defer proxy.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	keys, _ := secrets.NewManager(make([]byte, 32))
	h := &Hub{keys: keys, private: true, peers: map[string]*peer{}, waiting: map[string]map[string]func(){}}
	defer h.Close()
	n := Node{ID: embeddedID, GroupID: "g", Capacity: 2, Delivery: true, Enabled: true}
	h.installEmbedded(n, proxy.URL)
	ch := queue.Channel{ID: "webhook", AgentGroup: "g", Enabled: true, ConfigVersion: 1, ProviderType: "generic_webhook", ConfigJSON: testWebhookConfig, TimeoutMS: 5000}
	values, err := keys.Encrypt(map[string]string{"url": "http://127.0.0.1:1/test", "bearer_token": "test-only"}, secrets.ChannelAAD(ch.ID, ch.ProviderType))
	if err != nil {
		t.Fatal(err)
	}
	ch.CipherVersion, ch.Nonce, ch.Ciphertext = values.Version, values.Nonce, values.Ciphertext
	h.SyncChannels([]queue.Channel{ch})
	slots := h.Reserve("g", 2, ch.ID, nil)
	job := queue.ClaimedDelivery{PayloadJSON: `{"body":"{}"}`, LeaseUntil: time.Now().Add(time.Minute)}
	done := make(chan bool, 1)
	go func() {
		r, _, known := slots[0].Send(ctx, ch, job)
		slots[0].Release()
		done <- known && r.Success
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("webhook did not reach group proxy")
	}
	n.Enabled = false
	h.installEmbedded(n, proxy.URL)
	if len(h.Reserve("g", 1, ch.ID, nil)) != 0 {
		t.Fatal("disabled node scheduled")
	}
	n.Enabled, n.Capacity = true, 1
	h.installEmbedded(n, proxy.URL)
	if r, _, known := slots[1].Send(ctx, ch, job); !known || !r.Retryable || r.Success {
		t.Fatal("stale reservation executed")
	}
	slots[1].Release()
	if len(h.Reserve("g", 1, ch.ID, nil)) != 0 {
		t.Fatal("lost in-flight call on re-enable")
	}
	unblock()
	if !<-done {
		t.Fatal("in-flight request interrupted")
	}
	if slots := h.Reserve("g", 2, ch.ID, nil); len(slots) != 1 {
		t.Fatal("wrong capacity after drain")
	} else {
		slots[0].Release()
	}
}
