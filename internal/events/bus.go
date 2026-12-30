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
	mu   sync.RWMutex
	next uint64
	subs map[uint64]chan Event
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
		}
		b.mu.Unlock()
	}
}

// 高频投递事件在没有控制台订阅时可省去负载构造。订阅变化仍由 Publish 串行化。
func (b *Bus) HasSubscribers() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs) > 0
}

func (b *Bus) Publish(event Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subs {
		select {
		case ch <- event:
		default:
		}
	}
}
