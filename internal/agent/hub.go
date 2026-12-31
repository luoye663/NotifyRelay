package agent

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/update"
)

type peer struct {
	updates        *update.Status
	drainingUpdate bool
	sequence       uint64
	*link
	embedded                     *embeddedExecutor
	node                         Node
	groupProxy, version, failure string
	ready, pushReady             bool
	used                         int
	lastReserved                 uint64
	local, inner, phoneInner     bool
	generation                   uint64
	results                      map[string]*pendingTask
	dispatch                     sync.Mutex
	sent                         map[string]sentConfig
	serial                       uint64
	cached                       atomic.Int64
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.serve(w, r, false)
}

func (h *Hub) serve(w http.ResponseWriter, r *http.Request, local bool) {
	if r.Header.Get("Sec-WebSocket-Protocol") != protocol || r.Header.Get("Origin") != "" {
		http.Error(w, "unauthorized", 401)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{protocol}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	// 升级后不使用 HTTP 请求上下文，读写由节点会话独立取消。
	l := newLink(context.Background(), c)
	l.batches.metrics = h.batches
	defer l.cancel()
	ctx, stop := context.WithTimeout(l, 10*time.Second)
	p, err := h.accept(ctx, l, local)
	stop()
	if err != nil {
		return
	}
	defer func() {
		h.mu.Lock()
		if h.peers[p.node.ID] == p {
			delete(h.peers, p.node.ID)
			h.byGroup = nil
		}
		h.mu.Unlock()
		p.cancel()
		h.wake()
	}()
	h.mu.Lock()
	n := p.node
	enabled := h.pushEnabled
	p.phoneInner = n.phoneTLS(h.pushInner)
	phoneInner, gen := p.phoneInner, p.generation
	h.mu.Unlock()
	raw, _ := json.Marshal(n)
	if l.write(&pb.Envelope{Kind: pb.Envelope_WELCOME, SelfUpdate: true, Version: buildinfo.Version, Id: n.ID, Data: raw, PushEnabled: enabled, InnerTls: phoneInner, Generation: gen}) != nil {
		return
	}
	l.start()
	for {
		m, err := l.read(l)
		if err != nil {
			return
		}
		switch m.Kind {
		case pb.Envelope_UPDATE_STATUS:
			if !h.receiveUpdate(p, m) {
				return
			}
		case pb.Envelope_CONFIG_ACK:
			if m.SelfUpdate && !h.receiveUpdate(p, m) {
				return
			}
			h.mu.Lock()
			if p.updates == nil {
				h.mu.Unlock()
				return
			}
			if m.Generation != p.generation || m.InnerTls != p.phoneInner {
				h.mu.Unlock()
				continue
			}
			p.ready = true
			p.pushReady = m.PushEnabled && m.Error == "" && h.pushEnabled
			p.failure = ""
			if m.Error != "" {
				p.failure = "Failed to start the push listener"
			}
			h.mu.Unlock()
			h.wake()
		case pb.Envelope_RESULT:
			if m.Result == nil {
				return
			}
			h.mu.Lock()
			task := p.results[m.Id]
			h.mu.Unlock()
			if task == nil {
				continue
			}
			select {
			case task.result <- m.Result:
			default:
			}
		case pb.Envelope_TASK_ACK:
		case pb.Envelope_CHANNEL_CONFIG_ACK, pb.Envelope_CHANNEL_CONFIG_MISS, pb.Envelope_CHANNEL_INVALIDATE:
			if !h.cacheEvent(p, m) {
				return
			}
		case pb.Envelope_OPEN:
			h.mu.Lock()
			node := p.node
			phoneInner := p.phoneInner
			ok := !h.paused && !p.drainingUpdate && h.pushEnabled && p.pushReady && node.Push && !node.Draining && h.peers[node.ID] == p
			h.mu.Unlock()
			routes := node.Routes()
			if !ok || len(m.Id) != 26 || !((m.Transport == "tcp" && routes.TCP() && m.TlsVersion != "") || (m.Transport == "wss" && routes.WS() && phoneInner == (m.TlsVersion != ""))) {
				l.send(&pb.Envelope{Kind: pb.Envelope_CLOSE, Id: m.Id})
				continue
			}
			a, b := net.Pipe()
			s, ctx := l.add(m.Id, a)
			if s == nil {
				b.Close()
				return
			}
			go l.pipe(ctx, m.Id, s)
			go h.push.ServeAgent(ctx, b, node.ID, node.GroupID, m.Transport, m.TlsVersion, func() bool {
				h.mu.Lock()
				defer h.mu.Unlock()
				return h.peers[node.ID] == p && h.pushEnabled && p.Err() == nil && (m.Transport == "tcp" || p.phoneInner == phoneInner)
			})
		case pb.Envelope_DATA, pb.Envelope_CLOSE:
			l.route(m)
		default:
			return
		}
	}
}

type slot struct {
	hub        *Hub
	p          *peer
	id, proxy  string
	private    bool
	generation uint64
	history    *routeHistory
	version    int64
}

// GlobalProxy 返回生效的运行时代理，兼容管理页面不会回显的旧版加密配置。
func (h *Hub) GlobalProxy() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.global
}

// 节点投递和下载更新共用同一套继承规则，显式直连时终止继承。
func (p *peer) effectiveProxy(global string) string {
	for _, proxy := range []string{p.node.Proxy, p.groupProxy, global} {
		if proxy == "direct" {
			return ""
		}
		if proxy != "" {
			return proxy
		}
	}
	return ""
}

// 一个通道同一时间只登记一次，重复通知沿用原排队位置。
type slotWaiter struct {
	channel string
	wake    func()
}
type slotWaiters struct {
	order list.List
	index map[string]*list.Element
}

func (h *Hub) waitForSlot(group, channel string, wake func()) {
	if h.waiting == nil {
		h.waiting = make(map[string]*slotWaiters)
	}
	q := h.waiting[group]
	if q == nil {
		q = &slotWaiters{index: make(map[string]*list.Element)}
		h.waiting[group] = q
	}
	if entry := q.index[channel]; entry != nil {
		entry.Value = slotWaiter{channel, wake}
		return
	}
	q.index[channel] = q.order.PushBack(slotWaiter{channel, wake})
}

func (h *Hub) removeWaiter(group, channel string) {
	if q := h.waiting[group]; q != nil {
		if entry := q.index[channel]; entry != nil {
			q.order.Remove(entry)
			delete(q.index, channel)
			if q.order.Len() == 0 {
				delete(h.waiting, group)
			}
		}
	}
}

func (h *Hub) Reserve(group string, limit int, channel string, wake func()) []queue.Slot {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.paused || limit <= 0 {
		return nil
	}
	selection := h.selectGroup(group, channel, time.Now())
	defer clear(selection.available)
	if selection.total == 0 {
		if selection.reason == "busy" && wake != nil {
			h.waitForSlot(group, channel, wake)
		}
		return nil
	}
	h.removeWaiter(group, channel)
	n := min(limit, selection.total)
	slots := make([]queue.Slot, n)
	items := make([]slot, n)
	for i := range items {
		if h.choices != nil {
			h.choices.WithLabelValues(selection.strategy, selection.reason).Inc()
		}
		h.reservations++
		best := selection.take(h.reservations)
		items[i] = slot{hub: h, p: best, id: best.node.ID, proxy: best.effectiveProxy(h.global), private: h.private, generation: best.generation, history: h.route(best), version: h.channels[channel].ConfigVersion}
		slots[i] = &items[i]
	}
	return slots
}

func (s *slot) ID() string { return s.id }
func (s *slot) Release() {
	h := s.hub
	h.mu.Lock()
	s.p.used--
	group := s.p.node.GroupID
	var wake func()
	// 每个归还的名额只唤醒一个等待通道，避免整组同时查询数据库和抢锁。
	if q := h.waiting[group]; q != nil && h.peers[s.id] == s.p && remaining(s.p) > 0 {
		first := q.order.Front().Value.(slotWaiter)
		wake = first.wake
		h.removeWaiter(group, first.channel)
	}
	h.mu.Unlock()
	if wake != nil {
		wake()
	}
}

func (s *slot) Commit(c queue.Completion) {
	s.observe(c)
	if s.p.embedded == nil {
		s.p.send(&pb.Envelope{Kind: pb.Envelope_RESULT_ACK, Id: c.LeaseToken})
	}
}
func (s *slot) Send(ctx context.Context, c queue.Channel, d queue.ClaimedDelivery) (providers.SendResult, int64, bool) {
	p, h := s.p, s.hub
	if p.embedded != nil {
		return s.sendEmbedded(ctx, c, d)
	}
	pending := &pendingTask{channel: c.ID, delivery: d, result: make(chan *pb.Result, 1)}
	h.mu.Lock()
	// 领取事务期间可能改组、切换代理或进入维护。旧策略不能再下发到 Agent。
	if h.history[s.id] != s.history || h.channels[c.ID].ConfigVersion != s.version || p.node.Draining {
		h.mu.Unlock()
		return providers.SendResult{ProviderCode: "CONFIG_UNAVAILABLE", Retryable: true, Err: ErrInput}, 0, true
	}
	p.results[d.LeaseToken] = pending
	h.mu.Unlock()
	defer func() { h.mu.Lock(); delete(p.results, d.LeaseToken); h.mu.Unlock() }()
	task := &pb.Task{DeliveryId: d.ID, ChannelId: c.ID, Payload: []byte(d.PayloadJSON), TimeoutMs: int64(c.TimeoutMS), DeadlineMs: d.LeaseUntil.UnixMilli(), Proxy: s.proxy, PrivateTargets: s.private}
	if err := h.dispatchTask(p, pending, task); err != nil {
		if errors.Is(err, errSecret) {
			return providers.SendResult{ProviderCode: "SECRET_DECRYPT_FAILED", Err: err}, 0, true
		}
		return providers.SendResult{}, 0, false
	}
	select {
	case result := <-pending.result:
		if !time.Now().Before(d.LeaseUntil) {
			return providers.SendResult{}, 0, false
		}
		out := providers.SendResult{Success: result.Success, Retryable: result.Retryable, RetryAfter: time.Duration(result.RetryAfterMs) * time.Millisecond, HTTPStatus: int(result.Status), ProviderCode: result.Code, ProviderMessageID: result.MessageId, ResponseExcerpt: result.Excerpt}
		if result.Error != "" {
			out.Err = errors.New(result.Error)
		}
		return out, result.DurationMs, true
	case <-p.Done():
	case <-ctx.Done():
	case <-time.After(time.Until(d.LeaseUntil)):
	}
	return providers.SendResult{}, 0, false
}
