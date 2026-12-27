package agent

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/queue"
)

type peer struct {
	*link
	node                         Node
	groupProxy, version, failure string
	ready, pushReady             bool
	used                         int
	results                      map[string]chan *pb.Result
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 52 || r.Header.Get("Sec-WebSocket-Protocol") != protocol || r.Header.Get("Origin") != "" {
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
	defer l.cancel()
	c.SetReadLimit(4096)
	ctx, stop := context.WithTimeout(l, 10*time.Second)
	hello, err := l.read(ctx)
	if err != nil || hello.Kind != pb.Envelope_HELLO || len(hello.Version) > 128 {
		stop()
		return
	}
	p := &peer{link: l, version: hello.Version, results: map[string]chan *pb.Result{}}
	err = h.activate(ctx, p, token, hello)
	stop()
	if err != nil {
		return
	}
	c.SetReadLimit(maxFrame)
	defer func() {
		h.mu.Lock()
		if h.peers[p.node.ID] == p {
			delete(h.peers, p.node.ID)
		}
		h.mu.Unlock()
		p.cancel()
		h.wake()
	}()
	h.mu.Lock()
	n := p.node
	enabled := h.pushEnabled
	h.mu.Unlock()
	raw, _ := json.Marshal(n)
	if l.write(&pb.Envelope{Kind: pb.Envelope_WELCOME, Id: n.ID, Data: raw, PushEnabled: enabled}) != nil {
		return
	}
	l.start()
	for {
		m, err := l.read(l)
		if err != nil {
			return
		}
		switch m.Kind {
		case pb.Envelope_CONFIG_ACK:
			h.mu.Lock()
			p.ready = true
			p.pushReady = m.PushEnabled && m.Error == "" && h.pushEnabled
			p.failure = ""
			if m.Error != "" {
				p.failure = "推送端口启动失败"
			}
			h.mu.Unlock()
			h.wake()
		case pb.Envelope_RESULT:
			if m.Result == nil {
				return
			}
			h.mu.Lock()
			ch := p.results[m.Id]
			h.mu.Unlock()
			select {
			case ch <- m.Result:
			default:
			}
		case pb.Envelope_TASK_ACK:
		case pb.Envelope_OPEN:
			h.mu.Lock()
			node := p.node
			ok := h.pushEnabled && p.pushReady && node.Push && !node.Draining && h.peers[node.ID] == p
			h.mu.Unlock()
			routes := node.Routes()
			if !ok || len(m.Id) != 26 || !((m.Transport == "tcp" && routes.TCP()) || (m.Transport == "wss" && routes.WS())) {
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
			go h.push.ServeAgent(ctx, b, node.ID, node.GroupID, m.Transport, m.TlsVersion)
		case pb.Envelope_DATA, pb.Envelope_CLOSE:
			l.route(m)
		default:
			return
		}
	}
}

func (h *Hub) activate(ctx context.Context, p *peer, token string, m *pb.Envelope) error {
	h.change.Lock()
	defer h.change.Unlock()
	pin, err := base64.RawURLEncoding.Strict().DecodeString(m.Spki)
	if err != nil || len(pin) != 32 {
		return ErrInput
	}
	var raw, spki string
	var stored []byte
	err = h.db.Read.QueryRowContext(ctx, `SELECT n.config,g.proxy,n.token_hash,coalesce(n.spki,'') FROM agents n JOIN agent_groups g ON g.id=n.group_id WHERE n.token_hash=? OR (n.join_hash=? AND n.join_until>?)`, hash(token), hash(token), time.Now().UnixMilli()).Scan(&raw, &p.groupProxy, &stored, &spki)
	if err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(raw), &p.node); err != nil {
		return err
	}
	if stored == nil {
		// 长期令牌由节点先落盘，再一次性消费接入码。握手回包丢失仍可用原令牌重连。
		if len(m.Token) != 52 || m.Token == token {
			return ErrInput
		}
		res, err := h.db.Write.ExecContext(ctx, `UPDATE agents SET token_hash=?,spki=?,join_hash=NULL,join_until=NULL WHERE id=? AND join_hash=? AND join_until>?`, hash(m.Token), m.Spki, p.node.ID, hash(token), time.Now().UnixMilli())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrInput
		}
	} else if subtle.ConstantTimeCompare(stored, hash(token)) != 1 || spki != m.Spki {
		return ErrInput
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return ErrInput
	}
	if old := h.peers[p.node.ID]; old != nil {
		old.cancel()
	}
	h.peers[p.node.ID] = p
	return nil
}

type slot struct {
	hub       *Hub
	p         *peer
	id, proxy string
	private   bool
}

func (h *Hub) Reserve(group string, limit int, channel string, wake func()) []queue.Slot {
	h.mu.Lock()
	defer h.mu.Unlock()
	var slots []queue.Slot
	for len(slots) < limit {
		var best *peer
		for _, p := range h.peers {
			n := p.node
			if !p.ready || !n.Delivery || n.Draining || p.Err() != nil || n.GroupID != group {
				continue
			}
			// 同一级按剩余名额分配，主用全忙时等待，避免误用备用出口。
			if best == nil || n.Priority < best.node.Priority || n.Priority == best.node.Priority && (n.Capacity-p.used > best.node.Capacity-best.used) {
				best = p
			}
		}
		if best == nil || best.used >= best.node.Capacity {
			if best != nil && len(slots) == 0 && wake != nil {
				if h.waiting[group] == nil {
					h.waiting[group] = map[string]func(){}
				}
				h.waiting[group][channel] = wake
			}
			break
		}
		best.used++
		proxy := best.node.Proxy
		if proxy == "" {
			proxy = best.groupProxy
		}
		if proxy == "" {
			proxy = h.global
		}
		if proxy == "direct" {
			proxy = ""
		}
		slots = append(slots, &slot{h, best, best.node.ID, proxy, h.private})
	}
	return slots
}

func (s *slot) ID() string { return s.id }
func (s *slot) Release() {
	h := s.hub
	h.mu.Lock()
	s.p.used--
	group := s.p.node.GroupID
	waiters := h.waiting[group]
	delete(h.waiting, group)
	h.mu.Unlock()
	for _, wake := range waiters {
		wake()
	}
}

func (s *slot) Commit(token string) { s.p.send(&pb.Envelope{Kind: pb.Envelope_RESULT_ACK, Id: token}) }
func (s *slot) Send(ctx context.Context, c queue.Channel, d queue.ClaimedDelivery, secrets map[string]string) (providers.SendResult, int64, bool) {
	p, h := s.p, s.hub
	ch := make(chan *pb.Result, 1)
	h.mu.Lock()
	if h.peers[s.id] != p || p.node.GroupID != c.AgentGroup || !p.node.Delivery || p.Err() != nil {
		h.mu.Unlock()
		return providers.SendResult{}, 0, false
	}
	p.results[d.LeaseToken] = ch
	h.mu.Unlock()
	defer func() { h.mu.Lock(); delete(p.results, d.LeaseToken); h.mu.Unlock() }()
	task := &pb.Task{DeliveryId: d.ID, Provider: c.ProviderType, Config: []byte(c.ConfigJSON), Secrets: secrets, Payload: []byte(d.PayloadJSON), TimeoutMs: int64(c.TimeoutMS), DeadlineMs: d.LeaseUntil.UnixMilli(), Proxy: s.proxy, PrivateTargets: s.private}
	if !p.send(&pb.Envelope{Kind: pb.Envelope_TASK, Id: d.LeaseToken, Task: task}) {
		return providers.SendResult{}, 0, false
	}
	select {
	case result := <-ch:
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
