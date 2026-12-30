// Package events provides best-effort process-local invalidation events.
package events

import (
	"sync"
	"time"
)

type Event struct {
	Type string         `json:"type"`
	At   time.Time      `json:"at"`
	Data map[string]any `json:"data,omitempty"`
}

type Bus struct {
	mu      sync.RWMutex
	next    uint64
	subs    map[uint64]chan Event
	pending *changes
}

func NewBus() *Bus { return &Bus{subs: map[uint64]chan Event{}} }

func (b *Bus) Subscribe() (<-chan Event, func()) {
	b.mu.Lock()
	b.next++
	id := b.next
	ch := make(chan Event, 16)
	b.subs[id] = ch
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if current, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(current)
			if len(b.subs) == 0 {
				b.pending = nil
			}
		}
		b.mu.Unlock()
	}
}

// 列表收到失效提示后会重新查询数据库。高峰期每个窗口只发一次队列提示和
// 最后一条投递提示，避免逐条编码 JSON、刷新网络和挤掉升级进度等独立事件。
type changes struct {
	queue, delivery      time.Time
	id, channel, outcome string
}

func (b *Bus) QueueUpdated(at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.subs) > 0 {
		b.changesLocked().queue = at
	}
}

func (b *Bus) DeliveryUpdated(at time.Time, id, channel, outcome string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.subs) > 0 {
		c := b.changesLocked()
		c.delivery, c.id, c.channel, c.outcome = at, id, channel, outcome
	}
}

func (b *Bus) changesLocked() *changes {
	if b.pending != nil {
		return b.pending
	}
	c := new(changes)
	b.pending = c
	time.AfterFunc(100*time.Millisecond, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.pending != c {
			return
		}
		b.pending = nil
		if !c.queue.IsZero() {
			b.publishLocked(Event{Type: "queue.stats.updated", At: c.queue})
		}
		if !c.delivery.IsZero() {
			event := Event{Type: "delivery.updated", At: c.delivery}
			if c.id != "" {
				event.Data = map[string]any{"delivery_id": c.id, "channel_id": c.channel, "outcome": c.outcome}
			}
			b.publishLocked(event)
		}
	})
	return c
}

func (b *Bus) Publish(event Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	b.publishLocked(event)
}

func (b *Bus) publishLocked(event Event) {
	for _, ch := range b.subs {
		select {
		case ch <- event:
		default:
		}
	}
}
