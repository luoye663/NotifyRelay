package agent

import (
	"cmp"
	"container/heap"
	"context"
	"encoding/json"
	"math"
	"slices"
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
	h.byGroup = nil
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

// 成员或优先级改变才重建索引。在线状态、维护和容量仍在每批预留时检查。
func (h *Hub) groupPeers(group string) []*peer {
	if h.byGroup == nil {
		h.byGroup = make(map[string][]*peer)
		for _, p := range h.peers {
			g := p.node.GroupID
			h.byGroup[g] = append(h.byGroup[g], p)
		}
		for _, peers := range h.byGroup {
			slices.SortFunc(peers, func(a, b *peer) int {
				if n := cmp.Compare(a.node.Priority, b.node.Priority); n != 0 {
					return n
				}
				return cmp.Compare(a.node.ID, b.node.ID)
			})
		}
	}
	return h.byGroup[group]
}

type candidate struct {
	p         *peer
	score     float64
	preferred bool
}

type candidates []candidate

func (c candidates) Len() int { return len(c) }
func (c candidates) Less(i, j int) bool {
	if c[i].preferred != c[j].preferred {
		return c[i].preferred
	}
	// 容量相同时优先选择最久未获名额的节点，低负载下也能积累延迟样本。
	if a, b := remaining(c[i].p), remaining(c[j].p); a != b {
		return a > b
	}
	return c[i].p.lastReserved < c[j].p.lastReserved
}
func (c candidates) Swap(i, j int) { c[i], c[j] = c[j], c[i] }
func (c *candidates) Push(v any)   { *c = append(*c, v.(candidate)) }
func (c *candidates) Pop() any {
	n := len(*c) - 1
	v := (*c)[n]
	*c = (*c)[:n]
	return v
}

type selection struct {
	available        candidates
	strategy, reason string
	total            int
}

// 扫描一次所属组。在线的最高优先级即使全部忙也不降级。
// 同批次内 RTT、样本和路由配置使用一致的快照，只调整剩余名额。
// 预留与管理端试算都持有 h.mu，堆只在锁内使用。调用方在取走名额前
// 登记清空原切片，避免缓冲区持有已经离线的节点。
func (h *Hub) selectGroup(group, channel string, now time.Time) *selection {
	s := &h.selectionBuffer
	*s = selection{strategy: h.strategy(group), reason: "offline", available: s.available[:0]}
	peers := h.groupPeers(group)
	priority := math.MaxInt
	for _, p := range peers {
		n := &p.node
		if n.Priority > priority {
			break
		}
		if p.drainingUpdate || !p.ready || !n.Delivery || n.Draining || p.Err() != nil {
			continue
		}
		priority = n.Priority
		s.reason = "busy"
		if remaining(p) <= 0 {
			continue
		}
		if s.available == nil {
			s.available = make(candidates, 0, min(16, len(peers)))
		}
		c := candidate{p: p}
		if s.strategy == strategyLatency {
			v := h.sampleAt(n.ID, channel, now)
			if v.count < minSamples {
				c.score = -1
			} else {
				c.score = v.mean + float64(p.rttMS())
			}
		}
		s.available = append(s.available, c)
		s.total += remaining(p)
	}
	s.rank()
	return s
}

func (s *selection) rank() {
	if len(s.available) == 0 {
		return
	}
	s.reason = "capacity"
	if s.strategy == strategyLatency {
		if len(s.available) == 1 {
			s.reason = "only"
			return
		}
		fastest := math.Inf(1)
		for _, c := range s.available {
			fastest = min(fastest, c.score)
		}
		if fastest < 0 {
			s.reason = "cold"
		} else {
			selected := 0
			for i, c := range s.available {
				s.available[i].preferred = c.score-fastest < max(5, fastest*0.1)
				if s.available[i].preferred {
					selected++
				}
			}
			s.reason = "latency"
			if selected > 1 {
				s.reason = "close"
			}
		}
	}
	heap.Init(&s.available)
}

func (s *selection) take(seq uint64) *peer {
	best := s.available[0].p
	best.used++
	best.lastReserved = seq
	if len(s.available) == 1 {
		if remaining(best) == 0 {
			s.available = s.available[:0]
		}
		return best
	}
	if remaining(best) > 0 {
		heap.Fix(&s.available, 0)
	} else {
		heap.Pop(&s.available)
		// 最快或尚未积累样本的节点满载后，下一名额重新比较剩余节点。
		if s.strategy == strategyLatency {
			s.rank()
		}
	}
	return best
}

func (h *Hub) choose(group, channel string, now time.Time) (*peer, string) {
	s := h.selectGroup(group, channel, now)
	defer clear(s.available)
	if len(s.available) == 0 {
		return nil, s.reason
	}
	return s.available[0].p, s.reason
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
