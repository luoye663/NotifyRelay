// Package agent connects remote delivery and device gateways to the central queue.
package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

type Group struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Proxy   string `json:"proxy"`
	Backlog int    `json:"backlog"`
}

type Node struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	GroupID  string `json:"group_id"`
	Priority int    `json:"priority"`
	Capacity int    `json:"capacity"`
	Delivery bool   `json:"delivery"`
	Push     bool   `json:"push"`
	Draining bool   `json:"draining"`
	Proxy    string `json:"proxy"`
	Address  string `json:"address"`
	WSSURL   string `json:"wss_url"`
}

type Status struct {
	Devices int `json:"devices"`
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
	Groups []Group  `json:"groups"`
	Nodes  []Status `json:"nodes"`
}

type Hub struct {
	waiting map[string]map[string]func()
	db      *storage.Database
	push    *push.Service
	wake    func()
	// 管理操作与身份激活串行，吊销提交后旧凭据不能重新装入在线表。
	change      sync.Mutex
	mu          sync.Mutex
	peers       map[string]*peer
	global      string
	private     bool
	stopped     bool
	pushEnabled bool
}

func New(db *storage.Database, devices *push.Service, wake func()) *Hub {
	if wake == nil {
		wake = func() {}
	}
	return &Hub{waiting: map[string]map[string]func(){}, pushEnabled: devices != nil && devices.Enabled(), db: db, push: devices, wake: wake, peers: map[string]*peer{}}
}

func (h *Hub) Policy(v management.Settings) {
	var targets []*peer
	h.mu.Lock()
	enabled := h.push != nil && v.PushEnabled
	if enabled != h.pushEnabled {
		h.pushEnabled = enabled
		for _, p := range h.peers {
			if p.node.Push {
				p.pushReady = false
				targets = append(targets, p)
			}
		}
	}
	h.private = v.AllowPrivateWebhook
	h.global = ""
	if v.UseOutboundProxy {
		h.global = v.OutboundProxyURL
	}
	h.mu.Unlock()
	// 控制帧可能遇到网络背压，发送时不能持有全体节点的调度锁。
	for _, p := range targets {
		p.send(&pb.Envelope{Kind: pb.Envelope_CONFIG, PushEnabled: enabled})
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
	Action string `json:"action"`
	ID     string `json:"id"`
	Group  Group  `json:"group"`
	Node   Node   `json:"node"`
}

type Created struct {
	ID    string `json:"id"`
	Code  string `json:"code,omitempty"`
	Until int64  `json:"expires_at,omitempty"`
}

func (h *Hub) Change(ctx context.Context, c Change, actor channels.Actor) (Created, error) {
	h.change.Lock()
	defer h.change.Unlock()
	out := Created{ID: c.ID}
	now := time.Now()
	if c.ID == "" {
		out.ID = rand.Text()
	}
	err := storage.WithTx(ctx, h.db.Write, func(tx *sql.Tx) error {
		var res sql.Result
		var err error
		switch c.Action {
		case "group":
			g := c.Group
			g.Name = strings.TrimSpace(g.Name)
			if g.Name == "" || len(g.Name) > 100 || !validProxy(g.Proxy) {
				return ErrInput
			}
			if c.ID == "" {
				res, err = tx.ExecContext(ctx, "INSERT INTO agent_groups(id,name,proxy) VALUES(?,?,?)", out.ID, g.Name, g.Proxy)
			} else {
				res, err = tx.ExecContext(ctx, "UPDATE agent_groups SET name=?,proxy=? WHERE id=?", g.Name, g.Proxy, c.ID)
			}
		case "delete_group":
			res, err = tx.ExecContext(ctx, `DELETE FROM agent_groups WHERE id=? AND id!='default' AND NOT EXISTS(SELECT 1 FROM channels c,json_each(c.agent_groups) g WHERE c.archived_at_ms IS NULL AND g.value=agent_groups.id)`, c.ID)
		case "node":
			n := c.Node
			n.ID = out.ID
			n.Name = strings.TrimSpace(n.Name)
			c.Node = n
			if !n.valid() {
				return ErrInput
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
			out.Code = rand.Text() + rand.Text()
			out.Until = now.Add(10 * time.Minute).UnixMilli()
			res, err = tx.ExecContext(ctx, "UPDATE agents SET token_hash=NULL,spki=NULL,join_hash=?,join_until=? WHERE id=?", hash(out.Code), out.Until, out.ID)
		case "revoke":
			res, err = tx.ExecContext(ctx, "UPDATE agents SET join_hash=NULL,join_until=NULL,token_hash=NULL,spki=NULL WHERE id=?", c.ID)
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
		_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,created_at_ms) VALUES(?,'admin',?,?,'agent',?,?,?,?)`, rand.Text(), actor.ID, "agent."+c.Action, out.ID, actor.RequestID, actor.IPAddress, now.UnixMilli())
		return err
	})
	if err != nil {
		return Created{}, err
	}
	h.mu.Lock()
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
		if c.Action == "node" && p.node.GroupID == c.Node.GroupID && p.node.Delivery == c.Node.Delivery && p.node.Push == c.Node.Push && p.node.Address == c.Node.Address && p.node.WSSURL == c.Node.WSSURL {
			c.Node.ID = id
			p.node = c.Node
		} else {
			delete(h.peers, id)
			p.cancel()
		}
	}
	h.mu.Unlock()
	h.wake()
	return out, nil
}

func (h *Hub) Overview(ctx context.Context) (Overview, error) {
	o := Overview{Groups: []Group{}, Nodes: []Status{}}
	rows, err := h.db.Read.QueryContext(ctx, `WITH backlog AS (
        SELECT g.value AS group_id, count(*) AS total
        FROM deliveries d JOIN channels c ON c.id=d.channel_id, json_each(c.agent_groups) g
        WHERE d.status IN ('pending','retry') AND c.archived_at_ms IS NULL GROUP BY g.value
    )
    SELECT a.id,a.name,a.proxy,coalesce(b.total,0) FROM agent_groups a
    LEFT JOIN backlog b ON b.group_id=a.id ORDER BY a.name`)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var g Group
		if err = rows.Scan(&g.ID, &g.Name, &g.Proxy, &g.Backlog); err != nil {
			return o, err
		}
		o.Groups = append(o.Groups, g)
	}
	if err = rows.Err(); err != nil {
		return o, err
	}
	list, err := h.db.Read.QueryContext(ctx, `SELECT config,token_hash IS NOT NULL,coalesce(spki,''),count(a.agent_id),coalesce(sum(a.outcome='success'),0) FROM agents n LEFT JOIN delivery_attempts a ON a.agent_id=n.id AND a.agent_id<>'' AND a.started_at_ms>? AND a.finished_at_ms IS NOT NULL GROUP BY n.id ORDER BY n.name`, time.Now().Add(-24*time.Hour).UnixMilli())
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
		var raw string
		if err = list.Scan(&raw, &n.Registered, &n.Fingerprint, &n.Attempts, &n.Success); err != nil {
			return o, err
		}
		if err = json.Unmarshal([]byte(raw), &n.Node); err != nil {
			return o, err
		}
		h.mu.Lock()
		if p := h.peers[n.ID]; p != nil {
			n.Devices = counts[n.ID]
			n.Online = p.ready
			n.Inflight = p.used
			n.Version = p.version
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
}
