package agent

import (
	"container/list"
	"context"
	"sync"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
)

const cacheTTL = 30 * time.Minute
const cacheLimit = 1024

type entry struct {
	id         string
	version    int64
	config     sendConfig
	generation uint64
	last       time.Time
	pos        *list.Element
}

type refill struct {
	lease  string
	done   chan struct{}
	denied bool
}

// 缓存归单条连接所有。替换只移除索引，不修改已开始投递的只读配置。
type channelCache struct {
	mu      sync.Mutex
	items   map[string]*entry
	waiting map[string]*refill
	lru     list.List
	link    *link
}

func newCache(l *link) *channelCache {
	c := &channelCache{items: map[string]*entry{}, waiting: map[string]*refill{}, link: l}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-l.Done():
				return
			case now := <-ticker.C:
				c.mu.Lock()
				c.expire(now)
				c.mu.Unlock()
			}
		}
	}()
	return c
}

func (c *channelCache) remove(e *entry, notify bool) {
	id := e.id
	delete(c.items, id)
	c.lru.Remove(e.pos)
	if notify {
		c.link.send(&pb.Envelope{Kind: pb.Envelope_CHANNEL_INVALIDATE, Id: id, Generation: e.generation})
	}
}

func (c *channelCache) expire(now time.Time) {
	for c.lru.Len() > 0 {
		e := c.lru.Back().Value.(*entry)
		if c.lru.Len() <= cacheLimit && now.Sub(e.last) < cacheTTL {
			return
		}
		c.remove(e, true)
	}
}

func (c *channelCache) update(m *pb.Envelope) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.Kind == pb.Envelope_CHANNEL_CONFIG_REJECT {
		for id, req := range c.waiting {
			if req.lease == m.Id {
				delete(c.waiting, id)
				req.denied = true
				close(req.done)
				break
			}
		}
		return true
	}
	if m.Kind == pb.Envelope_CHANNEL_INVALIDATE {
		if e := c.items[m.Id]; e != nil && e.generation == m.Generation {
			c.remove(e, false)
		}
		return true
	}
	v := m.Channel
	if v == nil || v.ChannelId == "" || v.Version < 1 || v.Provider == "" || v.Provider == "notifyrelay" || m.Generation == 0 {
		return false
	}
	if e := c.items[v.ChannelId]; e != nil {
		if e.version > v.Version || m.Generation <= e.generation {
			return false
		}
		c.remove(e, false)
	}
	e := &entry{id: v.ChannelId, version: v.Version, last: time.Now(), generation: m.Generation,
		config: sendConfig{provider: v.Provider, raw: v.Config, secrets: v.Secrets}}
	e.pos = c.lru.PushFront(e)
	c.items[v.ChannelId] = e
	c.expire(e.last)
	if req := c.waiting[v.ChannelId]; req != nil {
		delete(c.waiting, v.ChannelId)
		close(req.done)
	}
	return c.link.send(&pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG_ACK, Id: v.ChannelId, Generation: e.generation})
}

// 同一通道的并发缺失只发一个请求。等待受租约约束，补发不创建新任务。
func (c *channelCache) get(ctx context.Context, m *pb.Envelope) *entry {
	id := m.Task.ChannelId
	for ctx.Err() == nil {
		c.mu.Lock()
		now := time.Now()
		c.expire(now)
		if e := c.items[id]; e != nil && e.version >= m.Task.ConfigVersion {
			e.last = now
			c.lru.MoveToFront(e.pos)
			c.mu.Unlock()
			return e
		}
		req := c.waiting[id]
		if req == nil {
			req = &refill{lease: m.Id, done: make(chan struct{})}
			c.waiting[id] = req
			c.link.send(&pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG_MISS, Id: m.Id})
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			c.mu.Lock()
			if req.lease == m.Id && c.waiting[id] == req {
				delete(c.waiting, id)
				close(req.done)
			}
			c.mu.Unlock()
		case <-req.done:
			// 合并请求的其余任务仍可用各自的有效租约重新申请。
			if req.denied && req.lease == m.Id {
				return nil
			}
		}
	}
	return nil
}

func (c *channelCache) run(providers *providerCache, m *pb.Envelope) *pb.Result {
	ctx, stop := context.WithDeadline(c.link, time.UnixMilli(m.Task.DeadlineMs))
	defer stop()
	for {
		e := c.get(ctx, m)
		if e == nil {
			if ctx.Err() == nil {
				return &pb.Result{Code: "CONFIG_UNAVAILABLE", Retryable: true, Error: "configuration refill rejected"}
			}
			return &pb.Result{Code: "TIMEOUT", Retryable: true, Error: "lease expired"}
		}
		// 并发任务可能等待首次解码。在调用平台的最后一步再次确认持有的快照仍有效。
		r := providers.execute(ctx, m.Task, &e.config, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.items[e.id] == e
		})
		if r == nil {
			continue
		}
		if !r.Success && authFailure(int(r.Status), r.Code) {
			c.mu.Lock()
			if c.items[e.id] == e {
				c.remove(e, true)
			}
			c.mu.Unlock()
		}
		return r
	}
}

func authFailure(status int, code string) bool {
	return status == 401 || code == "UNAUTHORIZED" || code == "AUTH_FAILED"
}
