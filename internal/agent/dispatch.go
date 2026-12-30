package agent

import (
	"errors"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/proto"
)

var errSecret = errors.New("channel secret decryption failed")

type pendingTask struct {
	channel  string
	delivery queue.ClaimedDelivery
	result   chan *pb.Result
}

type sentConfig struct {
	version    int64
	generation uint64
	ack        bool
}

type cacheMetrics struct {
	hits, misses, configs, bytes, invalidated, refills prometheus.Counter
}

func newCacheMetrics(registry *prometheus.Registry, h *Hub) *cacheMetrics {
	counter := func(name, help string) prometheus.Counter {
		c := prometheus.NewCounter(prometheus.CounterOpts{Name: "notifyrelay_agent_cache_" + name + "_total", Help: help})
		if registry != nil {
			registry.MustRegister(c)
		}
		return c
	}
	m := &cacheMetrics{
		counter("hits", "Tasks dispatched with a cached configuration."),
		counter("misses", "Tasks requiring a new configuration."),
		counter("configs", "Channel configurations sent."),
		counter("bytes", "Encoded configuration bytes sent."),
		counter("invalidations", "Invalidated channel configurations."),
		counter("refills", "Requested configuration refills."),
	}
	if registry != nil {
		registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "notifyrelay_agent_cache_entries", Help: "Acknowledged configurations on connected agents."}, func() float64 {
			h.mu.Lock()
			defer h.mu.Unlock()
			var count int64
			for _, p := range h.peers {
				if p.embedded != nil {
					count += int64(len(p.embedded.configs))
				} else {
					count += p.cached.Load()
				}
			}
			return float64(count)
		}))
	}
	return m
}

// 调度器保留密文快照，内嵌执行器同步淘汰旧凭据。独立节点的配置、失效和任务共用发送锁及 FIFO。
func (h *Hub) SyncChannels(channels []queue.Channel) {
	next := make(map[string]queue.Channel, len(channels))
	for _, ch := range channels {
		next[ch.ID] = ch
	}
	h.mu.Lock()
	h.clearChangedChannels(next)
	h.channels = next
	// 调度器重建后，旧运行时登记的回调不能再接收唤醒。
	clear(h.waiting)
	peers := make(map[*peer]string, len(h.peers))
	for _, p := range h.peers {
		if p.embedded != nil {
			for id, entry := range p.embedded.configs {
				ch, ok := next[id]
				if !ok || !ch.Enabled || ch.ConfigVersion != entry.version || ch.AgentGroup != p.node.GroupID {
					delete(p.embedded.configs, id)
				}
			}
			continue
		}
		peers[p] = p.node.GroupID
	}
	h.mu.Unlock()
	for p, group := range peers {
		p.dispatch.Lock()
		for id, old := range p.sent {
			ch, ok := next[id]
			if !ok || !ch.Enabled || ch.AgentGroup != group || ch.ConfigVersion != old.version {
				h.invalidate(p, id, old, true)
			}
		}
		p.dispatch.Unlock()
	}
}

func (h *Hub) invalidate(p *peer, id string, old sentConfig, notify bool) {
	delete(p.sent, id)
	if old.ack {
		p.cached.Add(-1)
	}
	h.metrics.invalidated.Inc()
	if notify {
		p.send(&pb.Envelope{Kind: pb.Envelope_CHANNEL_INVALIDATE, Id: id, Generation: old.generation})
	}
}

func (h *Hub) dispatchTask(p *peer, job *pendingTask, task *pb.Task) error {
	p.dispatch.Lock()
	defer p.dispatch.Unlock()
	h.mu.Lock()
	ch, ok := h.channels[job.channel]
	d := job.delivery
	valid := ok && h.peers[p.node.ID] == p && p.node.GroupID == ch.AgentGroup && p.node.Delivery && !p.node.Draining && p.Err() == nil &&
		(ch.Enabled || d.Kind == "test") && time.Now().Before(d.LeaseUntil) && p.results[d.LeaseToken] == job
	h.mu.Unlock()
	if !valid {
		return ErrInput
	}
	old, exists := p.sent[ch.ID]
	if exists && old.version != ch.ConfigVersion {
		h.invalidate(p, ch.ID, old, true)
		exists = false
	}
	// 缺失通知只能补发该连接上具体未完成租约所需的配置，不能按客户端指定的通道取密。
	if task == nil {
		// 更新后的配置可能已被别的任务排入发送队列。Agent 在同一控制队列里先发 ACK 再报缺失，
		// 因此当前版本仍未确认时，只需等待已发出的配置到达。
		if exists && !old.ack {
			return nil
		}
		var found bool
		err := h.db.Read.QueryRowContext(p, `SELECT EXISTS(SELECT 1 FROM deliveries d JOIN channels c ON c.id=d.channel_id
    WHERE d.id=? AND d.channel_id=? AND d.lease_token=? AND d.status='processing' AND d.lease_until_ms>?
    AND c.archived_at_ms IS NULL AND (c.enabled=1 OR d.kind='test') AND c.config_version=? AND (c.agent_groups ->> 0)=?)`, d.ID, ch.ID, d.LeaseToken, time.Now().UnixMilli(), ch.ConfigVersion, ch.AgentGroup).Scan(&found)
		if err != nil || !found {
			return ErrInput
		}
		h.metrics.refills.Inc()
	} else if exists {
		h.metrics.hits.Inc()
	} else {
		h.metrics.misses.Inc()
	}
	if !exists || task == nil {
		config := &pb.ChannelConfig{ChannelId: ch.ID, Version: ch.ConfigVersion, Provider: ch.ProviderType, Config: []byte(ch.ConfigJSON)}
		values, err := h.decrypt(ch)
		if err != nil {
			return err
		}
		config.Secrets = values
		p.serial++
		msg := &pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG, Channel: config, Generation: p.serial}
		if !p.send(msg) {
			return ErrInput
		}
		if exists && old.ack {
			p.cached.Add(-1)
		}
		p.sent[ch.ID] = sentConfig{version: ch.ConfigVersion, generation: p.serial}
		h.metrics.configs.Inc()
		h.metrics.bytes.Add(float64(proto.Size(msg)))
	}
	if task != nil {
		task.ConfigVersion = ch.ConfigVersion
		if !p.send(&pb.Envelope{Kind: pb.Envelope_TASK, Id: d.LeaseToken, Task: task}) {
			return ErrInput
		}
	}
	return nil
}

func (h *Hub) cacheEvent(p *peer, m *pb.Envelope) bool {
	if m.Kind == pb.Envelope_CHANNEL_CONFIG_MISS {
		h.mu.Lock()
		job := p.results[m.Id]
		h.mu.Unlock()
		if job == nil || h.dispatchTask(p, job, nil) != nil {
			// 在途租约可能刚过期或通道已改组。只拒绝该租约，避免中断同节点的其他投递和手机连接。
			return p.send(&pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG_REJECT, Id: m.Id})
		}
		return true
	}
	p.dispatch.Lock()
	defer p.dispatch.Unlock()
	old, ok := p.sent[m.Id]
	if !ok || old.generation != m.Generation {
		return true
	}
	if m.Kind == pb.Envelope_CHANNEL_INVALIDATE {
		h.invalidate(p, m.Id, old, false)
	} else if !old.ack {
		old.ack = true
		p.sent[m.Id] = old
		p.cached.Add(1)
	}
	return true
}

func (h *Hub) decrypt(ch queue.Channel) (map[string]string, error) {
	if ch.CipherVersion == 0 {
		return nil, nil
	}
	values, err := h.keys.Decrypt(secrets.Ciphertext{Version: ch.CipherVersion, Nonce: ch.Nonce, Ciphertext: ch.Ciphertext}, secrets.ChannelAAD(ch.ID, ch.ProviderType))
	if err != nil {
		return nil, errSecret
	}
	return values, nil
}
