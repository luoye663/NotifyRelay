package agent

import (
	"errors"
	"log/slog"
	"net"
	"testing"

	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
	"github.com/prometheus/client_golang/prometheus"
)

func TestEmbeddedPortRollbackAndRestart(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(ctx, t.TempDir())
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
