package agent

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	strategyCapacity = "capacity"
	strategyLatency  = "latency"
	sampleTTL        = 30 * time.Minute
	minSamples       = 5
)

type sample struct {
	mean  float64
	count int
	last  time.Time
}

// 路线快照按节点保留，断线重连仍可使用未过期的样本。换组或换代理时整体移除，
// 旧请求即使稍后提交，也无法将旧路线的样本写入新快照。
type routeHistory struct {
	group, proxy string
	channels     map[string]sample
}

func (h *Hub) initRouting(registry *prometheus.Registry) error {
	h.groups = map[string]Group{}
	h.history = map[string]*routeHistory{}
	rows, err := h.db.Read.Query("SELECT id,proxy,strategy FROM agent_groups")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Proxy, &g.Strategy); err != nil {
			return err
		}
		h.groups[g.ID] = g
	}
	h.choices = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_agent_routing_total", Help: "Execution slots reserved by strategy and selection reason."}, []string{"strategy", "reason"})
	if registry != nil {
		registry.MustRegister(h.choices)
	}
	return rows.Err()
}

func (h *Hub) strategy(group string) string {
	if h.groups[group].Strategy == strategyLatency {
		return strategyLatency
	}
	return strategyCapacity
}

func (h *Hub) route(p *peer) *routeHistory {
	if h.history == nil {
		h.history = map[string]*routeHistory{}
	}
	n := p.node
	hist := h.history[n.ID]
	if hist == nil {
		hist = &routeHistory{group: n.GroupID, proxy: n.Proxy, channels: map[string]sample{}}
		h.history[n.ID] = hist
	}
	return hist
}

func (h *Hub) clearChangedChannels(next map[string]queue.Channel) {
	for id, old := range h.channels {
		ch, ok := next[id]
		if ok && old.ConfigVersion == ch.ConfigVersion && old.AgentGroup == ch.AgentGroup {
			continue
		}
		for _, hist := range h.history {
			delete(hist.channels, id)
		}
	}
}

func (h *Hub) groupChanged(g Group) {
	if h.groups[g.ID].Proxy != g.Proxy {
		for id, hist := range h.history {
			if hist.group == g.ID && hist.proxy == "" {
				delete(h.history, id)
			}
		}
	}
	h.groups[g.ID] = g
}

func (h *Hub) globalChanged() {
	for id, hist := range h.history {
		if hist.proxy == "" && h.groups[hist.group].Proxy == "" {
			delete(h.history, id)
		}
	}
}

func (h *Hub) nodeChanged(n Node) {
	if hist := h.history[n.ID]; hist != nil && (hist.group != n.GroupID || hist.proxy != n.Proxy || !n.Delivery) {
		delete(h.history, n.ID)
	}
}

func (h *Hub) sampleAt(id, channel string, now time.Time) sample {
	hist := h.history[id]
	if hist == nil {
		return sample{}
	}
	value := hist.channels[channel]
	if value.count > 0 && now.Sub(value.last) >= sampleTTL {
		delete(hist.channels, channel)
		return sample{}
	}
	return value
}

// 只使用完成事务已提交的成功结果。任务排队、主从通信和写回时间不计入平台耗时。
func (s *slot) observe(c queue.Completion) {
	if c.Outcome != "success" || c.ProviderDurationMS == nil || *c.ProviderDurationMS < 0 {
		return
	}
	h := s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	ch, ok := h.channels[c.ChannelID]
	if !ok || s.history == nil || h.history[s.id] != s.history || ch.ConfigVersion != s.version || ch.AgentGroup != s.history.group || *c.ProviderDurationMS > int64(ch.TimeoutMS) {
		return
	}
	v := h.sampleAt(s.id, c.ChannelID, c.FinishedAt)
	elapsed := float64(*c.ProviderDurationMS)
	if v.count == 0 {
		v.mean = elapsed
	} else {
		v.mean += 0.2 * (elapsed - v.mean)
	}
	v.count++
	v.last = c.FinishedAt
	s.history.channels[c.ChannelID] = v
}

func (p *peer) rttMS() int64 {
	if p.embedded != nil {
		return 0
	}
	return p.rtt.Load()
}

func remaining(p *peer) int { return p.node.Capacity - p.used }

// 先确定在线的最高优先级，再排除满载节点。只有本级全部不可用才允许转向备用级。
// 比较差距时统一以最短耗时为基准，避免多个接近的节点因遍历顺序发生链式偏移。
func (h *Hub) choose(group, channel string, now time.Time) (*peer, string) {
	var available []*peer
	priority := math.MaxInt
	for _, p := range h.peers {
		n := p.node
		if p.drainingUpdate || !p.ready || !n.Delivery || n.Draining || p.Err() != nil || n.GroupID != group || n.Priority > priority {
			continue
		}
		if n.Priority < priority {
			priority = n.Priority
			available = available[:0]
		}
		if remaining(p) > 0 {
			available = append(available, p)
		}
	}
	if priority == math.MaxInt {
		return nil, "offline"
	}
	if len(available) == 0 {
		return nil, "busy"
	}
	best := available[0]
	for _, p := range available[1:] {
		if remaining(p) > remaining(best) {
			best = p
		}
	}
	if h.strategy(group) == strategyCapacity {
		return best, "capacity"
	}
	if len(available) == 1 {
		return best, "only"
	}
	scores := make([]float64, len(available))
	fastest := math.Inf(1)
	for i, p := range available {
		v := h.sampleAt(p.node.ID, channel, now)
		if v.count < minSamples {
			return best, "cold"
		}
		scores[i] = v.mean + float64(p.rttMS())
		fastest = min(fastest, scores[i])
	}
	best = nil
	reason := "latency"
	for i, p := range available {
		if scores[i]-fastest >= max(5, fastest*0.1) {
			continue
		}
		if best != nil {
			reason = "close"
		}
		if best == nil || remaining(p) > remaining(best) {
			best = p
		}
	}
	return best, reason
}

type Performance struct {
	Channel  string            `json:"channel_id"`
	Group    string            `json:"group_id"`
	Strategy string            `json:"strategy"`
	Reason   string            `json:"reason"`
	Selected string            `json:"selected,omitempty"`
	Nodes    []NodePerformance `json:"nodes"`
}
type NodePerformance struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Samples  int      `json:"samples"`
	Provider *float64 `json:"provider_ms"`
	RTT      *int64   `json:"rtt_ms"`
	Estimate *float64 `json:"estimated_ms"`
}

// 按需读取本通道所属组的节点，不在列表轮询中展开通道和节点的笛卡尔积。
func (h *Hub) Performance(ctx context.Context, channel string) (Performance, error) {
	h.mu.Lock()
	ch, ok := h.channels[channel]
	h.mu.Unlock()
	if !ok || ch.ProviderType == "notifyrelay" {
		return Performance{}, ErrInput
	}
	out := Performance{Channel: channel, Group: ch.AgentGroup, Nodes: []NodePerformance{}}
	rows, err := h.db.Read.QueryContext(ctx, "SELECT config FROM agents WHERE group_id=? ORDER BY name", ch.AgentGroup)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var n Node
		if err := rows.Scan(&raw); err != nil {
			return out, err
		}
		if err := json.Unmarshal([]byte(raw), &n); err != nil {
			return out, err
		}
		if n.Delivery {
			out.Nodes = append(out.Nodes, NodePerformance{ID: n.ID, Name: n.Name})
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	best, reason := h.choose(out.Group, channel, now)
	out.Strategy, out.Reason = h.strategy(out.Group), reason
	if best != nil {
		out.Selected = best.node.ID
	}
	for i := range out.Nodes {
		row := &out.Nodes[i]
		v := h.sampleAt(row.ID, channel, now)
		row.Samples = v.count
		if v.count > 0 {
			row.Provider = &v.mean
		}
		if p := h.peers[row.ID]; p != nil && p.ready && p.Err() == nil {
			rtt := p.rttMS()
			row.RTT = &rtt
			if v.count >= minSamples {
				estimate := v.mean + float64(rtt)
				row.Estimate = &estimate
			}
		}
	}
	return out, nil
}
