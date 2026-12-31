package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/storage"
)

// 与 V4 目录中的独立节点 ID 等长，固定值不参与接入码注册。
const embeddedID = "EMBEDDED000000000000000000"

type embeddedExecutor struct {
	providers providerCache
	configs   map[string]*embeddedConfig
}
type embeddedConfig struct {
	version int64
	last    time.Time
	config  sendConfig
}

// 管理修改沿用同一 peer 和 used 计数，缩容、停用后立即重启也要扣除尚未返回的平台请求。
func (h *Hub) installEmbedded(n Node, proxy string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.peers[embeddedID]
	if p == nil {
		ctx, cancel := context.WithCancel(context.Background())
		p = &peer{link: &link{Context: ctx, cancel: cancel}, embedded: &embeddedExecutor{}, version: buildinfo.Version, local: true}
		h.peers[embeddedID] = p
		go h.expireEmbedded(p)
	}
	h.nodeChanged(n)
	p.generation++
	p.embedded.configs = make(map[string]*embeddedConfig)
	p.node, p.groupProxy, p.ready = n, proxy, n.Enabled
	p.phoneInner = n.phoneTLS(h.pushInner)
	p.pushReady = n.Enabled && n.Push && h.pushEnabled
}

// 没有新任务时也按独立 Agent 的空闲期限释放明文凭据。
func (h *Hub) expireEmbedded(p *peer) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-p.Done():
			return
		case now := <-ticker.C:
			h.mu.Lock()
			for id, entry := range p.embedded.configs {
				if now.Sub(entry.last) >= cacheTTL {
					delete(p.embedded.configs, id)
				}
			}
			h.mu.Unlock()
		}
	}
}

func (h *Hub) StartEmbedded(ctx context.Context) error {
	h.change.Lock()
	defer h.change.Unlock()
	var n Node
	var raw, proxy string
	var enabled bool
	err := h.db.Read.QueryRowContext(ctx, `SELECT a.config,a.embedded_enabled,g.proxy FROM agents a JOIN agent_groups g ON g.id=a.group_id WHERE a.id=? AND a.node_type='embedded'`, embeddedID).Scan(&raw, &enabled, &proxy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if json.Unmarshal([]byte(raw), &n) != nil || !n.valid() || n.ID != embeddedID {
		return ErrInput
	}
	n.Enabled, n.Type = enabled, "embedded"
	finish, err := h.prepareEdge(ctx, n, h.pushEnabled, h.pushInner)
	if err != nil {
		return err
	}
	h.installEmbedded(n, proxy)
	finish(true)
	h.wake()
	return nil
}

func (h *Hub) prepareEdge(ctx context.Context, n Node, enabled, inner bool) (func(bool), error) {
	if h.edge == nil && n.Push && n.Enabled {
		if h.push == nil {
			return nil, ErrInput
		}
		edge, err := h.push.NewEmbeddedEdge(ctx, h.serveEmbedded)
		if err != nil {
			return nil, err
		}
		h.edge = edge
	}
	if h.edge == nil {
		return func(bool) {}, nil
	}
	routes := n.Routes()
	routes.InnerTLS = n.phoneTLS(inner)
	return h.edge.PrepareRoutes(enabled && n.Enabled && n.Push, routes)
}

// 设备握手直接交给主节点，沿用目录授权、设备认证、收件箱与回执。登录期间变更分组或安全策略须再次核验。
func (h *Hub) serveEmbedded(ctx context.Context, conn net.Conn, transport, version string) {
	h.mu.Lock()
	p := h.peers[embeddedID]
	if p == nil || h.paused {
		h.mu.Unlock()
		conn.Close()
		return
	}
	group := p.node.GroupID
	h.mu.Unlock()
	valid := func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return p.pushReady && !p.node.Draining && p.Err() == nil && p.node.GroupID == group && (transport == "tcp" || p.phoneInner == (version != ""))
	}
	if !valid() {
		conn.Close()
		return
	}
	h.push.ServeAgent(ctx, conn, embeddedID, group, transport, version, valid)
}

func (h *Hub) changeEmbedded(ctx context.Context, c Change, actor channels.Actor) (Created, error) {
	n := c.Node
	n.Name = strings.TrimSpace(n.Name)
	n.ID, n.Type = embeddedID, "embedded"
	if h.stopped || (c.ID != "" && c.ID != embeddedID) || !n.valid() || n.AgentInner != nil {
		return Created{}, ErrInput
	}
	h.mu.Lock()
	var old Node
	if p := h.peers[embeddedID]; p != nil {
		old = p.node
	}
	h.mu.Unlock()
	if !c.Confirm && ((old.phoneTLS(h.pushInner) && !n.phoneTLS(h.pushInner)) || (n.PushInner != nil && !*n.PushInner && old.PushInner == nil)) {
		return Created{}, ErrInput
	}
	finish, err := h.prepareEdge(ctx, n, h.pushEnabled, h.pushInner)
	if err != nil {
		return Created{}, err
	}
	var pin, proxy string
	if h.edge != nil {
		pin, _ = h.edge.TLSIdentity()
	}
	raw, _ := json.Marshal(n)
	err = storage.WithTx(ctx, h.db.Write, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT proxy FROM agent_groups WHERE id=?", n.GroupID).Scan(&proxy); err != nil {
			return err
		}
		enabled := 0
		if n.Enabled {
			enabled = 1
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO agents(id,group_id,name,config,node_type,embedded_enabled,spki)
   VALUES(?,?,?,?,'embedded',?,?) ON CONFLICT(id) DO UPDATE SET group_id=excluded.group_id,name=excluded.name,
   config=excluded.config,embedded_enabled=excluded.embedded_enabled,spki=excluded.spki`, embeddedID, n.GroupID, n.Name, string(raw), enabled, pin)
		if err != nil {
			return err
		}
		c.Node = n
		return auditChange(ctx, tx, c, actor, embeddedID, time.Now())
	})
	if err != nil {
		finish(false)
		return Created{}, err
	}
	h.installEmbedded(n, proxy)
	finish(true)
	if h.push != nil {
		h.push.DropAgentWSS(embeddedID, n.phoneTLS(h.pushInner))
		if old.GroupID != n.GroupID {
			h.push.DropAgentGroup(embeddedID, n.GroupID)
		}
	}
	h.wake()
	return Created{ID: embeddedID}, nil
}

func (s *slot) sendEmbedded(ctx context.Context, c queue.Channel, d queue.ClaimedDelivery) (providers.SendResult, int64, bool) {
	h, p := s.hub, s.p
	valid := func() bool {
		ch, ok := h.channels[c.ID]
		return ok && p.ready && p.Err() == nil && p.generation == s.generation && h.history[s.id] == s.history && !p.node.Draining && p.node.Delivery &&
			ch.AgentGroup == p.node.GroupID && ch.ConfigVersion == c.ConfigVersion && (ch.Enabled || d.Kind == "test") && time.Now().Before(d.LeaseUntil)
	}
	// 只有确认尚未调用平台时才允许按普通重试处理，已开始的请求由队列的工作上下文负责排空。
	changed := providers.SendResult{ProviderCode: "CONFIG_UNAVAILABLE", Retryable: true, Err: errors.New("embedded configuration changed")}
	h.mu.Lock()
	if !valid() {
		h.mu.Unlock()
		return changed, 0, true
	}
	cache := p.embedded.configs
	now := time.Now()
	entry := cache[c.ID]
	if entry == nil || entry.version != c.ConfigVersion || now.Sub(entry.last) >= cacheTTL {
		values, err := h.decrypt(c)
		if err != nil {
			h.mu.Unlock()
			return providers.SendResult{ProviderCode: "SECRET_DECRYPT_FAILED", Err: err}, 0, true
		}
		if entry == nil && len(cache) >= cacheLimit {
			var oldest string
			for id, e := range cache {
				if oldest == "" || e.last.Before(cache[oldest].last) {
					oldest = id
				}
			}
			delete(cache, oldest)
		}
		entry = &embeddedConfig{version: c.ConfigVersion, config: sendConfig{
			provider: c.ProviderType, raw: []byte(c.ConfigJSON), secrets: values,
		}}
		cache[c.ID] = entry
	}
	entry.last = now
	h.mu.Unlock()
	result, duration, ok := p.embedded.providers.deliver(ctx, invocation{
		timeout: int64(c.TimeoutMS), deadline: d.LeaseUntil, proxy: s.proxy, private: s.private,
		config: &entry.config, payload: []byte(d.PayloadJSON),
	}, func() bool { h.mu.Lock(); defer h.mu.Unlock(); return valid() && p.embedded.configs[c.ID] == entry })
	if !ok {
		return changed, 0, true
	}
	if !time.Now().Before(d.LeaseUntil) {
		return providers.SendResult{}, 0, false
	}
	if !result.Success && authFailure(result.HTTPStatus, result.ProviderCode) {
		h.mu.Lock()
		if p.embedded.configs[c.ID] == entry {
			delete(p.embedded.configs, c.ID)
		}
		h.mu.Unlock()
	}
	return result, duration, true
}
