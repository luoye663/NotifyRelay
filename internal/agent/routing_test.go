package agent

import (
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
)

func TestLatencyRoutingByChannelPriorityAndFreshness(t *testing.T) {
	h := &Hub{groups: map[string]Group{"g": {Strategy: strategyLatency}}, peers: map[string]*peer{}}
	add := func(id string, priority, capacity int, rtt int64) *peer {
		p := &peer{node: Node{ID: id, Delivery: true, GroupID: "g", Priority: priority, Capacity: capacity}, ready: true, link: testLink(t, 2)}
		p.rtt.Store(rtt)
		h.peers[id] = p
		return p
	}
	local := add("local", 1, 8, 200)
	local.embedded = &embeddedExecutor{}
	hk := add("hk", 1, 4, 30)
	backup := add("backup", 2, 100, 1)
	now := time.Now()
	h.channels = map[string]queue.Channel{}
	for _, id := range []string{"tg", "wx"} {
		h.channels[id] = queue.Channel{ID: id, AgentGroup: "g", ConfigVersion: 1, TimeoutMS: 1000}
	}
	record := func(p *peer, ch string, ms int64, count int) {
		s := slot{hub: h, id: p.node.ID, history: h.route(p), version: 1}
		for range count {
			s.observe(queue.Completion{Outcome: "success", ChannelID: ch, ProviderDurationMS: &ms, FinishedAt: now})
		}
	}
	check := func(ch string, want *peer, basis string) {
		t.Helper()
		got, reason := h.choose("g", ch, now)
		if got != want || reason != basis {
			t.Fatalf("%s got %p %s want %p %s", ch, got, reason, want, basis)
		}
	}
	record(local, "tg", 280, 5)
	record(hk, "tg", 65, 4)
	check("tg", local, "cold")
	record(hk, "tg", 65, 1)
	check("tg", hk, "latency")
	record(local, "wx", 25, 5)
	record(hk, "wx", 70, 5)
	check("wx", local, "latency")
	record(hk, "tg", 165, 1)
	if v := h.sampleAt("hk", "tg", now); v.mean != 85 || v.count != 6 {
		t.Fatalf("EWMA %+v", v)
	}
	h.route(local).channels["tg"] = sample{mean: 125, last: now, count: 5}
	check("tg", local, "close")
	h.route(local).channels["tg"] = sample{mean: 34, last: now, count: 5}
	h.route(hk).channels["tg"] = sample{mean: 0, last: now, count: 5}
	check("tg", local, "close")
	local.used, hk.used = 8, 4
	check("tg", nil, "busy")
	local.node.Draining = true
	hk.cancel()
	check("tg", backup, "only")
	local.used, local.node.Draining = 0, false
	hk.link = testLink(t, 1)
	hk.used = 0
	now = now.Add(sampleTTL)
	check("tg", local, "cold")
	if v := h.sampleAt("hk", "tg", now); v.count != 0 {
		t.Fatal("stale samples")
	}
}

func TestRoutingHistoryInvalidationAndAdminQuery(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	keys, _ := secrets.NewManager(make([]byte, 32))
	h, err := New(db, nil, nil, keys, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	actor := channels.Actor{ID: "admin"}
	group := Group{Name: "默认组", Strategy: strategyLatency}
	change := func(c Change) {
		t.Helper()
		if _, err := h.Change(ctx, c, actor); err != nil {
			t.Fatal(err)
		}
	}
	change(Change{Action: "group", ID: "default", Group: group})
	n := Node{Name: "local", GroupID: "default", Delivery: true, Capacity: 4, Enabled: true}
	change(Change{Action: "embedded", Node: n})
	ch := queue.Channel{ID: "telegram", AgentGroup: "default", ConfigVersion: 1, TimeoutMS: 1000}
	h.SyncChannels([]queue.Channel{ch})
	record := func() queue.Slot {
		s := h.Reserve("default", 1, ch.ID, nil)[0]
		s.Release()
		ms := int64(20)
		for range 5 {
			s.Commit(queue.Completion{ChannelID: ch.ID, Outcome: "success", ProviderDurationMS: &ms, FinishedAt: time.Now()})
		}
		return s
	}
	check := func(want int) {
		t.Helper()
		v, e := h.Performance(ctx, ch.ID)
		if e != nil || v.Strategy != "latency" || len(v.Nodes) != 1 || v.Nodes[0].Samples != want || v.Selected != embeddedID {
			t.Fatalf("%+v %v", v, e)
		}
		if want == 5 && (v.Nodes[0].Estimate == nil || *v.Nodes[0].Estimate != 20) {
			t.Fatal("incorrect estimated time")
		}
	}
	s := record()
	ms := int64(1)
	s.Commit(queue.Completion{ChannelID: ch.ID, Outcome: "retry", ProviderDurationMS: &ms, FinishedAt: time.Now()})
	check(5)
	group.Proxy = "http://proxy.example"
	change(Change{Action: "group", ID: "default", Group: group})
	s.Commit(queue.Completion{ChannelID: ch.ID, Outcome: "success", ProviderDurationMS: &ms, FinishedAt: time.Now()})
	check(0)
	record()
	n.Proxy = "direct"
	change(Change{Action: "embedded", Node: n})
	check(0)
	s = record()
	ch.ConfigVersion++
	h.SyncChannels([]queue.Channel{ch})
	s.Commit(queue.Completion{ChannelID: ch.ID, Outcome: "success", ProviderDurationMS: &ms, FinishedAt: time.Now()})
	check(0)
	record()
	ch.AgentGroup = "other"
	h.SyncChannels([]queue.Channel{ch})
	if h.sampleAt(embeddedID, ch.ID, time.Now()).count != 0 {
		t.Fatal("history survived group change")
	}
}

func TestSlotWaitersFIFOAndReload(t *testing.T) {
	h := &Hub{peers: map[string]*peer{"node": {node: Node{ID: "node", GroupID: "g", Capacity: 1, Delivery: true}, ready: true, link: testLink(t, 1)}}}
	var order string
	reserve := func(id string) []queue.Slot { return h.Reserve("g", 1, id, func() { order += id }) }
	first := reserve("owner")
	for _, id := range []string{"a", "b", "a", "c"} {
		if len(reserve(id)) != 0 {
			t.Fatal("capacity exceeded")
		}
	}
	first[0].Release()
	if order != "a" {
		t.Fatal(order)
	}
	reserve("a")[0].Release()
	if order != "ab" {
		t.Fatal(order)
	}
	h.SyncChannels(nil)
	reserve("b")[0].Release()
	if order != "ab" {
		t.Fatal("stale wake", order)
	}
}
