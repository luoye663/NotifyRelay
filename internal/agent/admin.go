// Package agent connects remote delivery and device gateways to the central queue.
package agent

import (
	"context"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/update"
	"github.com/prometheus/client_golang/prometheus"
)

type Group struct {
	Strategy string `json:"strategy"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Proxy    string `json:"proxy"`
	Backlog  int    `json:"backlog"`
}

type Node struct {
	Type       string `json:"node_type"`
	Enabled    bool   `json:"enabled"`
	AgentInner *bool  `json:"agent_wss_inner_tls"`
	PushInner  *bool  `json:"push_wss_inner_tls"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	GroupID    string `json:"group_id"`
	Priority   int    `json:"priority"`
	Capacity   int    `json:"capacity"`
	Delivery   bool   `json:"delivery"`
	Push       bool   `json:"push"`
	Draining   bool   `json:"draining"`
	Proxy      string `json:"proxy"`
	Address    string `json:"address"`
	WSSURL     string `json:"wss_url"`
}

type Status struct {
	Update           *update.Status `json:"update,omitempty"`
	Batching         bool           `json:"batching"`
	BatchFrames      uint64         `json:"batch_frames"`
	AverageBatchSize float64        `json:"average_batch_size"`
	EffectiveAgent   bool           `json:"effective_agent_wss_inner_tls"`
	EffectivePush    bool           `json:"effective_push_wss_inner_tls"`
	Transport        string         `json:"transport,omitempty"`
	TLSVersion       string         `json:"tls_version,omitempty"`
	Cached           int            `json:"cached_channels"`
	Devices          int            `json:"devices"`
	Node
	Registered  bool   `json:"registered"`
	Online      bool   `json:"online"`
	Version     string `json:"version"`
	Inflight    int    `json:"inflight"`
	RTT         int64  `json:"rtt_ms"`
	Fingerprint string `json:"server_spki_sha256,omitempty"`
	Error       string `json:"error,omitempty"`
	Attempts    int    `json:"attempts"`
	Success     int    `json:"success"`
}

type Overview struct {
	AgentInner        bool     `json:"agent_wss_inner_tls"`
	PushInner         bool     `json:"push_wss_inner_tls"`
	MasterFingerprint string   `json:"master_fingerprint"`
	Groups            []Group  `json:"groups"`
	Nodes             []Status `json:"nodes"`
}

type Hub struct {
	reportUpdate          func(string, update.Progress)
	paused                bool
	groups                map[string]Group
	history               map[string]*routeHistory
	choices               *prometheus.CounterVec
	signer                *mldsa.PrivateKey
	cert                  *tls.Certificate
	keys                  *secrets.Manager
	channels              map[string]queue.Channel
	metrics               *cacheMetrics
	batches               *batchMetrics
	agentInner, pushInner bool
	waiting               map[string]*slotWaiters
	byGroup               map[string][]*peer
	selectionBuffer       selection
	reservations          uint64
	db                    *storage.Database
	push                  *push.Service
	edge                  *push.Service
	wake                  func()
	// 管理操作与身份激活串行，吊销提交后旧凭据不能重新装入在线表。
	change      sync.Mutex
	mu          sync.Mutex
	peers       map[string]*peer
	global      string
	private     bool
	stopped     bool
	pushEnabled bool
}

func New(db *storage.Database, devices *push.Service, wake func(), keys *secrets.Manager, registry *prometheus.Registry) (*Hub, error) {
	if wake == nil {
		wake = func() {}
	}
	h := &Hub{keys: keys, agentInner: true, pushInner: true, pushEnabled: devices != nil && devices.Enabled(), db: db, push: devices, wake: wake, peers: map[string]*peer{}}
	if err := h.initIdentity(keys); err != nil {
		return nil, err
	}
	if err := h.initRouting(registry); err != nil {
		return nil, err
	}
	h.batches = newBatchMetrics(registry)
	h.metrics = newCacheMetrics(registry, h)
	return h, nil
}

func (n Node) agentTLS(global bool) bool {
	if n.AgentInner != nil {
		return *n.AgentInner
	}
	return global
}

func (n Node) phoneTLS(global bool) bool {
	if n.WSSURL == "" {
		return true
	}
	if n.PushInner != nil {
		return *n.PushInner
	}
	return global
}

func (h *Hub) Policy(v management.Settings) error {
	finish, err := h.PreparePolicy(v)
	if err == nil {
		finish(true)
	}
	return err
}

// 全局开关与节点编辑共用变更锁。数据库提交前占好新端口，回滚时保持旧监听与策略。
func (h *Hub) PreparePolicy(v management.Settings) (func(bool), error) {
	h.change.Lock()
	h.mu.Lock()
	var n Node
	if p := h.peers[embeddedID]; p != nil {
		n = p.node
	}
	h.mu.Unlock()
	finish, err := h.prepareEdge(context.Background(), n, v.PushEnabled, v.PushWSSInnerTLS)
	if err != nil {
		h.change.Unlock()
		return nil, err
	}
	return func(commit bool) {
		defer h.change.Unlock()
		if commit {
			h.applyPolicy(v)
		}
		finish(commit)
	}, nil
}

func (h *Hub) applyPolicy(v management.Settings) {
	h.mu.Lock()
	h.agentInner, h.pushInner = v.AgentWSSInnerTLS, v.PushWSSInnerTLS
	enabled := h.push != nil && v.PushEnabled
	changed := enabled != h.pushEnabled
	h.pushEnabled = enabled
	var updates []func()
	for id, p := range h.peers {
		if p.embedded != nil {
			p.phoneInner = p.node.phoneTLS(h.pushInner)
			p.pushReady = p.ready && p.node.Push && enabled
			inner := p.phoneInner
			if h.push != nil {
				updates = append(updates, func() { h.push.DropAgentWSS(embeddedID, inner) })
			}
			continue
		}
		if !p.local && p.inner != p.node.agentTLS(h.agentInner) {
			delete(h.peers, id)
			h.byGroup = nil
			p.cancel()
		} else if p.node.Push && (changed || p.phoneInner != p.node.phoneTLS(h.pushInner)) {
			updates = append(updates, h.configLocked(p))
		}
	}
	oldProxy, oldPrivate := h.global, h.private
	h.private = v.AllowPrivateWebhook
	h.global = ""
	if v.UseOutboundProxy {
		h.global = v.OutboundProxyURL
	}
	if oldProxy != h.global {
		h.globalChanged()
	}
	if oldPrivate != h.private {
		clear(h.history)
	}
	h.mu.Unlock()
	for _, apply := range updates {
		apply()
	}
}

// 只在节点真正应用新策略后恢复手机入口。旧 ACK 不能覆盖较新的设置。
func (h *Hub) configLocked(p *peer) func() {
	p.generation++
	p.pushReady = false
	p.phoneInner = p.node.phoneTLS(h.pushInner)
	m := &pb.Envelope{Kind: pb.Envelope_CONFIG, PushEnabled: h.pushEnabled, InnerTls: p.phoneInner, Generation: p.generation}
	id := p.node.ID
	return func() {
		if h.push != nil {
			h.push.DropAgentWSS(id, m.InnerTls)
		}
		p.send(m)
	}
}

func validProxy(raw string) bool {
	if raw == "" || raw == "direct" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == ""
}

func (n Node) valid() bool {
	return len(n.Name) > 0 && len(n.Name) <= 100 && n.Priority >= 0 && n.Priority <= 65535 && n.Capacity >= 1 && n.Capacity <= 512 && validProxy(n.Proxy) &&
		(n.Delivery || n.Push) && (!n.Push || n.Address != "" || n.WSSURL != "") &&
		(n.Address == "" || config.ValidPushAddress(n.Address, true)) && (n.WSSURL == "" || config.ValidWSSURL(n.WSSURL))
}

func (n Node) Routes() push.Routes {
	mode := "auto"
	if n.Address == "" {
		mode = "wss"
	} else if n.WSSURL == "" {
		mode = "tcp"
	}
	return push.Routes{Mode: mode, Address: n.Address, WSSURL: n.WSSURL, InnerTLS: true, MaxHeartbeat: 60}
}

func hash(v string) []byte { d := sha256.Sum256([]byte(v)); return d[:] }

var ErrInput = errors.New("invalid agent operation")

type Change struct {
	Confirm bool   `json:"confirm_wss_proxy_access,omitempty"`
	Action  string `json:"action"`
	ID      string `json:"id"`
	Group   Group  `json:"group"`
	Node    Node   `json:"node"`
}

type Created struct {
	ID    string `json:"id"`
	Code  string `json:"code,omitempty"`
	Until int64  `json:"expires_at,omitempty"`
}

func (h *Hub) Change(ctx context.Context, c Change, actor channels.Actor) (Created, error) {
	h.change.Lock()
	defer h.change.Unlock()
	if c.Action == "embedded" {
		return h.changeEmbedded(ctx, c, actor)
	}
	if c.ID == embeddedID || h.stopped {
		return Created{}, ErrInput
	}
	out := Created{ID: c.ID}
	now := time.Now()
	if c.ID == "" {
		out.ID = rand.Text()
	}
	err := h.db.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		var res sql.Result
		var err error
		switch c.Action {
		case "group":
			g := c.Group
			g.Name = strings.TrimSpace(g.Name)
			if g.Strategy == "" {
				g.Strategy = h.strategy(c.ID)
			}
			if g.Strategy != strategyCapacity && g.Strategy != strategyLatency {
				return ErrInput
			}
			g.ID = out.ID
			c.Group = g
			if g.Name == "" || len(g.Name) > 100 || !validProxy(g.Proxy) {
				return ErrInput
			}
			if c.ID == "" {
				res, err = tx.ExecContext(ctx, "INSERT INTO agent_groups(id,name,proxy,strategy) VALUES(?,?,?,?)", out.ID, g.Name, g.Proxy, g.Strategy)
			} else {
				res, err = tx.ExecContext(ctx, "UPDATE agent_groups SET name=?,proxy=?,strategy=? WHERE id=?", g.Name, g.Proxy, g.Strategy, c.ID)
			}
		case "delete_group":
			res, err = tx.ExecContext(ctx, `DELETE FROM agent_groups WHERE id=? AND id!='default' AND NOT EXISTS(SELECT 1 FROM channels c,`+h.db.JSONEach()+`(c.agent_groups) g WHERE c.archived_at_ms IS NULL AND g.value=agent_groups.id)`, c.ID)
		case "node":
			n := c.Node
			n.ID = out.ID
			n.Type, n.Enabled = "standalone", true
			n.Name = strings.TrimSpace(n.Name)
			c.Node = n
			if !n.valid() {
				return ErrInput
			}
			if !c.Confirm {
				var old Node
				if c.ID != "" {
					var previous string
					if tx.QueryRowContext(ctx, "SELECT config FROM agents WHERE id=?", n.ID).Scan(&previous) != nil || json.Unmarshal([]byte(previous), &old) != nil {
						return ErrInput
					}
				}
				if (old.agentTLS(h.agentInner) && !n.agentTLS(h.agentInner)) || (old.phoneTLS(h.pushInner) && !n.phoneTLS(h.pushInner)) ||
					(n.AgentInner != nil && !*n.AgentInner && old.AgentInner == nil) || (n.PushInner != nil && !*n.PushInner && old.PushInner == nil) {
					return ErrInput
				}
			}
			raw, _ := json.Marshal(n)
			if c.ID != "" {
				res, err = tx.ExecContext(ctx, "UPDATE agents SET name=?,group_id=?,config=? WHERE id=?", n.Name, n.GroupID, string(raw), n.ID)
				break
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO agents(id,group_id,name,config) VALUES(?,?,?,?)", n.ID, n.GroupID, n.Name, string(raw)); err != nil {
				return err
			}
			fallthrough
		case "register":
			secret := rand.Text() + rand.Text()
			out.Code = joinCode(out.ID, h.signer.PublicKey().Bytes(), secret)
			out.Until = now.Add(10 * time.Minute).UnixMilli()
			res, err = tx.ExecContext(ctx, "UPDATE agents SET auth_public_key=NULL,spki=NULL,join_hash=?,join_until=? WHERE id=?", hash(secret), out.Until, out.ID)
		case "revoke":
			res, err = tx.ExecContext(ctx, "UPDATE agents SET join_hash=NULL,join_until=NULL,auth_public_key=NULL,spki=NULL WHERE id=?", c.ID)
		case "delete":
			res, err = tx.ExecContext(ctx, "DELETE FROM agents WHERE id=?", c.ID)
		case "disconnect":
			res, err = tx.ExecContext(ctx, "UPDATE agents SET name=name WHERE id=?", c.ID)
		default:
			return ErrInput
		}
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return ErrInput
		}
		return auditChange(ctx, tx, c, actor, out.ID, now)
	})
	if err != nil {
		return Created{}, err
	}
	var update func()
	h.mu.Lock()
	switch c.Action {
	case "group":
		h.groupChanged(c.Group)
	case "delete_group":
		delete(h.groups, c.ID)
	case "node":
		h.nodeChanged(c.Node)
	case "delete", "register", "revoke":
		delete(h.history, c.ID)
	}
	for id, p := range h.peers {
		if c.Action == "group" {
			if p.node.GroupID == c.ID {
				p.groupProxy = c.Group.Proxy
			}
			continue
		}
		if id != c.ID {
			continue
		}
		if c.Action == "node" && p.node.GroupID == c.Node.GroupID && p.node.Delivery == c.Node.Delivery && p.node.Push == c.Node.Push && p.node.Address == c.Node.Address && p.node.WSSURL == c.Node.WSSURL && (p.local || p.inner == c.Node.agentTLS(h.agentInner)) {
			c.Node.ID = id
			p.node = c.Node
			if p.node.Push && p.phoneInner != p.node.phoneTLS(h.pushInner) {
				update = h.configLocked(p)
			}
		} else {
			delete(h.peers, id)
			h.byGroup = nil
			p.cancel()
		}
	}
	h.mu.Unlock()
	if update != nil {
		update()
	}
	h.wake()
	return out, nil
}

func (h *Hub) Overview(ctx context.Context) (Overview, error) {
	h.mu.Lock()
	o := Overview{AgentInner: h.agentInner, PushInner: h.pushInner, MasterFingerprint: masterFingerprint(h.signer.PublicKey().Bytes()), Groups: []Group{}, Nodes: []Status{}}
	h.mu.Unlock()
	// 每个有积压的通道只展开一次分组，同一通道的任务计入它所属的每个组。
	rows, err := h.db.Read.QueryContext(ctx, `WITH backlog AS (
        SELECT g.value AS group_id, CAST(sum(d.pending_retry_count) AS BIGINT) AS total
        FROM `+h.db.ChannelQueueCounts()+` d JOIN channels c ON c.id=d.channel_id, `+h.db.JSONEach()+`(c.agent_groups) g
        WHERE c.archived_at_ms IS NULL AND d.pending_retry_count>0 GROUP BY g.value
    )
    SELECT a.id,a.name,a.proxy,a.strategy,coalesce(b.total,0) FROM agent_groups a
    LEFT JOIN backlog b ON b.group_id=a.id ORDER BY a.name`)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var g Group
		if err = rows.Scan(&g.ID, &g.Name, &g.Proxy, &g.Strategy, &g.Backlog); err != nil {
			return o, err
		}
		o.Groups = append(o.Groups, g)
	}
	if err = rows.Err(); err != nil {
		return o, err
	}
	list, err := h.db.Read.QueryContext(ctx, `SELECT config,n.node_type,n.embedded_enabled,auth_public_key IS NOT NULL,coalesce(spki,''),count(a.agent_id),coalesce(count(*) FILTER (WHERE a.outcome='success'),0) FROM agents n LEFT JOIN delivery_attempts a ON a.agent_id=n.id AND a.agent_id<>'' AND a.started_at_ms>? AND a.finished_at_ms IS NOT NULL GROUP BY n.id ORDER BY n.name`, time.Now().Add(-24*time.Hour).UnixMilli())
	if err != nil {
		return o, err
	}
	defer list.Close()
	var counts map[string]int
	if h.push != nil {
		counts = h.push.AgentDevices()
	}
	for list.Next() {
		var n Status
		var raw, typ string
		var enabled bool
		if err = list.Scan(&raw, &typ, &enabled, &n.Registered, &n.Fingerprint, &n.Attempts, &n.Success); err != nil {
			return o, err
		}
		if err = json.Unmarshal([]byte(raw), &n.Node); err != nil {
			return o, err
		}
		h.mu.Lock()
		n.Type, n.Enabled = typ, typ != "embedded" || enabled
		n.EffectiveAgent, n.EffectivePush = n.agentTLS(h.agentInner), n.phoneTLS(h.pushInner)
		if p := h.peers[n.ID]; p != nil {
			n.Batching = p.embedded == nil
			n.BatchFrames = p.batches.frames.Load()
			if n.BatchFrames > 0 {
				n.AverageBatchSize = float64(p.batches.items.Load()) / float64(n.BatchFrames)
			}
			n.Transport = "wss"
			if p.embedded != nil {
				n.Transport = "embedded"
				n.EffectiveAgent = false
			} else if p.local {
				n.Transport = "unix"
			} else if p.inner {
				n.TLSVersion = "TLS 1.3"
			}
			n.Cached = int(p.cached.Load())
			if p.embedded != nil {
				n.Cached = len(p.embedded.configs)
			}
			n.Devices = counts[n.ID]
			n.Online = p.ready
			n.Inflight = p.used
			n.Version = p.version
			if p.embedded == nil {
				u := h.updateLocked(p)
				n.Update = &u
			}
			n.RTT = p.rtt.Load()
			n.Error = p.failure
		}
		h.mu.Unlock()
		o.Nodes = append(o.Nodes, n)
	}
	return o, list.Err()
}

func (h *Hub) Close() {
	h.change.Lock()
	defer h.change.Unlock()
	h.mu.Lock()
	h.stopped = true
	for _, p := range h.peers {
		p.cancel()
	}
	h.mu.Unlock()
	if h.edge != nil {
		h.edge.Close()
	}
}

func auditChange(ctx context.Context, tx *sql.Tx, c Change, actor channels.Actor, id string, now time.Time) error {
	summary := []byte("{}")
	if c.Action == "embedded" {
		summary, _ = json.Marshal(map[string]any{"enabled": c.Node.Enabled, "push_wss_inner_tls": c.Node.PushInner})
	} else if c.Action == "node" {
		summary, _ = json.Marshal(map[string]any{"agent_wss_inner_tls": c.Node.AgentInner, "push_wss_inner_tls": c.Node.PushInner})
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(?,'admin',?,?,'agent',?,?,?,?,?)`, rand.Text(), actor.ID, "agent."+c.Action, id, actor.RequestID, actor.IPAddress, string(summary), now.UnixMilli())
	return err
}
