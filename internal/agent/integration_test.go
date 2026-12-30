package agent

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentpb "github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/proto"
)

func waitFor(t *testing.T, f func() bool) {
	t.Helper()
	for start := time.Now(); time.Since(start) < 5*time.Second; time.Sleep(10 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("timed out")
}

func TestDistributedDelivery(t *testing.T) {
	t.Run("standalone", func(t *testing.T) { testDistributedDelivery(t, false) })
	t.Run("embedded", func(t *testing.T) { testDistributedDelivery(t, true) })
}

func testDistributedDelivery(t *testing.T, embedded bool) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	keys, _ := secrets.NewManager(make([]byte, 32))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ws, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		ln.Close()
		t.Fatal(err)
	}
	wsAddr := ws.Addr().String()
	proxy := httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: wsAddr}))
	defer proxy.Close()
	ws.Close()
	ln.Close()
	devices := push.New(db, keys, push.Options{Bind: addr, WSBind: wsAddr, MaxConnections: 32}, prometheus.NewRegistry(), log)
	devices.StartMaster(true)
	defer devices.Close()
	registry := builtin.MustRegistry()
	store := storage.QueueStore{DB: db}
	id := ids.NewULIDGenerator()
	q := queue.NewManager(store, registry, keys, clock.System{}, id, log, nil)
	hub, err := New(db, devices, q.AgentsChanged, keys, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	q.SetDispatcher(hub)
	q.SetOnCompleted(func(c queue.Completion) { devices.Wake(c.ChannelID) })
	cs := channels.NewService(storage.ChannelStore{DB: db}, registry, keys, clock.System{}, id)
	actor := channels.Actor{ID: "admin"}
	fake, err := cs.Create(ctx, channels.CreateInput{Name: "test", ProviderType: "fake", Config: map[string]any{"mode": "success"}}, actor)
	if err != nil {
		t.Fatal(err)
	}
	native, err := cs.Create(ctx, channels.CreateInput{Name: "phone", ProviderType: "notifyrelay", Config: map[string]any{}}, actor)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := cs.Test(ctx, fake.ID, actor)
	if err != nil {
		t.Fatal(err)
	}
	expired, err := cs.Test(ctx, fake.ID, actor)
	if err != nil {
		t.Fatal(err)
	}
	assertBacklog := func(want int) {
		t.Helper()
		view, err := hub.Overview(ctx)
		if err != nil || len(view.Groups) != 1 || view.Groups[0].ID != "default" || view.Groups[0].Backlog != want {
			t.Fatalf("groups=%+v err=%v, want default backlog %d", view.Groups, err, want)
		}
	}
	assertBacklog(2)
	if _, err = db.Write.Exec(`UPDATE messages SET expires_at_ms=? WHERE id=(SELECT message_id FROM deliveries WHERE id=?)`, time.Now().Add(150*time.Millisecond).UnixMilli(), expired); err != nil {
		t.Fatal(err)
	}
	if err = q.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer q.Close(context.Background())
	cs.SetOnChange(q.Reload)
	cs.SetOnTestEnqueued(func(ch string) { q.Wake(ch) })
	mux := http.NewServeMux()
	mux.Handle(Path, hub)
	mux.HandleFunc(wire.DirectoryPath, hub.Directory)
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	n := Node{Name: "HK", GroupID: "default", Capacity: 2, Priority: 10, Push: true, Delivery: true, Address: addr, WSSURL: strings.Replace(proxy.URL, "https://", "wss://", 1) + wire.WSPath}
	action := "node"
	if embedded {
		action = "embedded"
	}
	code, err := hub.Change(ctx, Change{Action: action, Node: n}, actor)
	if err != nil {
		t.Fatal(err)
	}
	if d, e := store.Get(ctx, delivery); e != nil || d.AttemptCount != 0 || d.Status != "pending" {
		t.Fatalf("offline task %+v %v", d, e)
	}
	waitFor(t, func() bool {
		v, e := store.Get(ctx, expired)
		return e == nil && v.Status == "cancelled" && v.AttemptCount == 0 && v.LastErrorCode == "MESSAGE_EXPIRED"
	})
	assertBacklog(1)
	start := func(o Options) {
		child, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- Run(child, o, log) }()
		t.Cleanup(func() {
			stop()
			select {
			case <-time.After(3 * time.Second):
				t.Error("agent failed to exit")
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	if embedded {
		if code.Code != "" || code.ID != embeddedID {
			t.Fatal("embedded enrollment")
		}
		n.Enabled = true
		if _, err = hub.Change(ctx, Change{Action: action, ID: code.ID, Node: n}, actor); err != nil {
			t.Fatal(err)
		}
	} else {
		start(Options{Dir: t.TempDir(), Code: code.Code, Master: "wss" + strings.TrimPrefix(server.URL, "https") + Path, Client: server.Client(), Push: push.Options{Bind: addr, WSBind: wsAddr, MaxConnections: 32}})
	}
	waitFor(t, func() bool {
		d, e := store.Get(ctx, delivery)
		return e == nil && d.Status == "succeeded" && len(d.Attempts) == 1 && d.Attempts[0].AgentID == code.ID && d.Attempts[0].ProviderDurationMS != nil
	})
	// 模拟 Agent 已淘汰配置，但主节点尚未获知。下一次投递应在原租约内补发并且只执行一次。
	hub.mu.Lock()
	initial := hub.peers[code.ID]
	hub.mu.Unlock()
	if !embedded {
		generation := func() uint64 {
			initial.dispatch.Lock()
			defer initial.dispatch.Unlock()
			return initial.sent[fake.ID].generation
		}
		old := generation()
		if old == 0 || !initial.send(&agentpb.Envelope{Kind: agentpb.Envelope_CHANNEL_INVALIDATE, Id: fake.ID, Generation: old}) {
			t.Fatal("missing initial configuration")
		}
		refill, err := cs.Test(ctx, fake.ID, actor)
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool {
			d, e := store.Get(ctx, refill)
			return e == nil && d.Status == "succeeded" && d.AttemptCount == 1 && len(d.Attempts) == 1 && generation() == old+1 && initial.cached.Load() == 1
		})
	}
	pair, err := devices.Pair(ctx, native.ID, actor)
	if err != nil || pair.Version != 4 {
		t.Fatal(err)
	}
	seed, _ := base64.RawURLEncoding.DecodeString(pair.Secret)
	salt := make([]byte, 32)
	key := wire.DeviceKey(seed, salt)
	if _, e := wire.Nodes(ctx, server.Client(), server.URL, pair.DeviceID, make([]byte, 32), salt); e == nil {
		t.Fatal("accepted invalid proof")
	}
	nodes, err := wire.Nodes(ctx, server.Client(), server.URL, pair.DeviceID, key, salt)
	if err != nil || len(nodes) != 1 || !nodes[0].Online {
		t.Fatalf("directory: %+v %v", nodes, err)
	}
	cred := wire.Credential{Address: addr, DeviceID: pair.DeviceID, ServerSPKI: nodes[0].ServerSPKI, Key: key}
	private, err := hub.Change(ctx, Change{Action: "group", Group: Group{Name: "other"}}, actor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cs.Update(ctx, native.ID, channels.UpdateInput{AgentGroups: []string{private.ID}}, actor); err != nil {
		t.Fatal(err)
	}
	empty, err := wire.Nodes(ctx, server.Client(), server.URL, pair.DeviceID, key, salt)
	if err != nil || len(empty) != 0 {
		t.Fatalf("unauthorized directory: %+v %v", empty, err)
	}
	// 已缓存的旧地址也要在登录时校验当前授权，拒绝后配对码仍可使用。
	if invalid, e := wire.Dial(ctx, cred, salt, &pb.Auth{}); e == nil {
		invalid.Close()
		t.Fatal("unauthorized agent accepted")
	}
	if _, err = cs.Update(ctx, native.ID, channels.UpdateInput{AgentGroups: []string{private.ID, "default"}}, actor); err != nil {
		t.Fatal(err)
	}
	phone, err := wire.Dial(ctx, cred, salt, &pb.Auth{})
	if err != nil {
		t.Fatal(err)
	}
	defer phone.Close()
	phone.SetDeadline(time.Now().Add(4 * time.Second))
	receive := func(kind byte) []byte {
		t.Helper()
		f, e := phone.In.Read(phone, wire.MaxBody)
		if e != nil || f.Type != kind {
			t.Fatalf("unexpected frame %d, %v", f.Type, e)
		}
		return f.Body
	}
	receive(wire.SyncEnd)
	msg, err := cs.Test(ctx, native.ID, actor)
	if err != nil {
		t.Fatal(err)
	}
	var notification pb.Push
	if proto.Unmarshal(receive(wire.Push), &notification) != nil || notification.DeliveryId != msg {
		t.Fatal("wrong message")
	}
	if err = phone.Out.Write(phone, wire.Ack, &pb.Receipt{DeliveryIds: []string{msg}}); err != nil {
		t.Fatal(err)
	}
	receive(wire.ReceiptOK)
	var acked bool
	if err = db.Read.QueryRow("SELECT ack_ms IS NOT NULL FROM push_inbox WHERE delivery_id=?", msg).Scan(&acked); err != nil || !acked {
		t.Fatal("receipt before commit", err)
	}
	// 设备切换到同一 Agent 的 WSS 入口时沿用绑定，已提交的消息不会再次下发。
	phone.Close()
	cred.InnerTLS = true
	cred.WSSURL = nodes[0].WSSURL
	phone, err = wire.DialWSS(ctx, cred, nil, &pb.Auth{}, proxy.Client())
	if err != nil {
		t.Fatal(err)
	}
	defer phone.Close()
	phone.SetDeadline(time.Now().Add(5 * time.Second))
	receive(wire.SyncEnd)
	if st, e := devices.Status(ctx, native.ID); e != nil || st.Transport != "wss" || st.AgentID != code.ID {
		t.Fatal("wrong WSS session", e)
	}

	// 单独切换手机策略不应断开主从通道。再分别切换主从策略，覆盖四种组合。
	n.PushInner = new(bool)
	if _, e := hub.Change(ctx, Change{Action: action, ID: code.ID, Node: n}, actor); e == nil {
		t.Fatal("unconfirmed downgrade")
	}
	if _, e := hub.Change(ctx, Change{Action: action, ID: code.ID, Node: n, Confirm: true}, actor); e != nil {
		t.Fatal(e)
	}
	waitFor(t, func() bool { st, e := devices.Status(ctx, native.ID); return e == nil && !st.Online })
	phone.Close()
	checkMode := func(master, inner bool) {
		t.Helper()
		waitFor(t, func() bool {
			list, e := wire.Nodes(ctx, server.Client(), server.URL, pair.DeviceID, key, nil)
			hub.mu.Lock()
			defer hub.mu.Unlock()
			p := hub.peers[code.ID]
			return e == nil && len(list) == 1 && list[0].Online && list[0].InnerTLS == inner && p != nil && p.inner == (master && !embedded)
		})
		cred.InnerTLS = !inner
		if wrong, e := wire.DialWSS(ctx, cred, nil, &pb.Auth{}, proxy.Client()); e == nil {
			wrong.Close()
			t.Fatal("incorrect policy accepted")
		}
		cred.InnerTLS = inner
		phone, err = wire.DialWSS(ctx, cred, nil, &pb.Auth{}, proxy.Client())
		if err != nil {
			t.Fatal(err)
		}
		phone.SetDeadline(time.Now().Add(4 * time.Second))
		receive(wire.SyncEnd)
		st, e := devices.Status(ctx, native.ID)
		if e != nil || st.InnerTLS != inner {
			t.Fatal("wrong negotiated mode", e)
		}
		msg, e := cs.Test(ctx, native.ID, actor)
		if e != nil {
			t.Fatal(e)
		}
		var pushed pb.Push
		if proto.Unmarshal(receive(wire.Push), &pushed) != nil || pushed.DeliveryId != msg {
			t.Fatal("message mismatch")
		}
		if e = phone.Out.Write(phone, wire.Ack, &pb.Receipt{DeliveryIds: []string{msg}}); e != nil {
			t.Fatal(e)
		}
		receive(wire.ReceiptOK)
	}
	checkMode(true, false)
	hub.mu.Lock()
	same := hub.peers[code.ID] == initial
	hub.mu.Unlock()
	if !same {
		t.Fatal("phone policy reconnected agent")
	}
	hub.Policy(management.Settings{PushEnabled: true, PushWSSInnerTLS: true})
	phone.Close()
	checkMode(false, false)
	n.PushInner = nil
	if _, e := hub.Change(ctx, Change{Action: action, ID: code.ID, Node: n}, actor); e != nil {
		t.Fatal(e)
	}
	phone.Close()
	checkMode(false, true)
	hub.Policy(management.Settings{PushEnabled: true, PushWSSInnerTLS: true, AgentWSSInnerTLS: true})
	phone.Close()
	checkMode(true, true)
	defer phone.Close()

	path := filepath.Join(t.TempDir(), "local.sock")
	closeUDS, err := hub.ListenLocal(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeUDS()
	backup, err := hub.Change(ctx, Change{Action: "node", Node: Node{Name: "backup", GroupID: "default", Priority: 20, Capacity: 2, Delivery: true}}, actor)
	if err != nil {
		t.Fatal(err)
	}
	start(Options{Master: "unix://" + path, Dir: t.TempDir(), Code: backup.Code})
	waitFor(t, func() bool {
		v, err := hub.Overview(ctx)
		return err == nil && len(v.Nodes) == 2 && v.Nodes[0].Online && v.Nodes[1].Online
	})
	slots := hub.Reserve("default", 3, "", nil)
	if len(slots) != 2 || slots[0].ID() != code.ID {
		t.Fatalf("unexpected number of slots: %d", len(slots))
	}
	for _, slot := range slots {
		slot.Release()
	}
	n.Draining = true
	if _, err = hub.Change(ctx, Change{Action: action, ID: code.ID, Node: n}, actor); err != nil {
		t.Fatal(err)
	}
	slots = hub.Reserve("default", 1, "", nil)
	if len(slots) != 1 || slots[0].ID() != backup.ID {
		t.Fatal("maintenance did not switch delivery")
	}
	slots[0].Release()
	if st, e := devices.Status(ctx, native.ID); e != nil || !st.Online {
		t.Fatal("maintenance interrupted active device", e)
	}
	if nodes, e := wire.Nodes(ctx, server.Client(), server.URL, pair.DeviceID, key, nil); e != nil || len(nodes) != 0 {
		t.Fatal("draining agent still in directory", e)
	}
	hub.Policy(management.Settings{AgentWSSInnerTLS: true, PushWSSInnerTLS: true, PushEnabled: false})
	waitFor(t, func() bool { st, e := devices.Status(ctx, native.ID); return e == nil && !st.Online })
	hub.Policy(management.Settings{AgentWSSInnerTLS: true, PushWSSInnerTLS: true, PushEnabled: true})
	waitFor(t, func() bool { tcp, wss := hub.Listening(); return tcp && wss })
	remove := Change{Action: "revoke", ID: code.ID}
	if embedded {
		n.Enabled = false
		remove = Change{Action: action, ID: code.ID, Node: n}
	}
	if _, err = hub.Change(ctx, remove, actor); err != nil {
		t.Fatal(err)
	}
	second, err := cs.Test(ctx, fake.ID, actor)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		d, e := store.Get(ctx, second)
		return e == nil && d.Status == "succeeded" && d.Attempts[0].AgentID == backup.ID
	})
}
