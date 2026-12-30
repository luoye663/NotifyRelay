package ingest

import (
	"errors"

	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/operations"
)

var ErrMemoryLimit = errors.New("ingest request exceeds memory budget")

// Reservation 只由一个阶段持有。HTTP 提交成功后移交给 Writer，客户端断开也不能提前归还。
type Reservation struct {
	budget       *operations.IngestBudget
	metrics      *observability.Metrics
	limit, bytes int64
}

func (w *Writer) Reserve() *Reservation {
	return &Reservation{budget: w.budget, metrics: w.metrics, limit: w.budget.Snapshot().BudgetBytes}
}

func (r *Reservation) Release() {
	r.budget.Release(r.bytes)
	r.bytes = 0
}

func (r *Reservation) grow(n int64) error {
	if n > r.limit-r.bytes {
		if r.metrics != nil {
			r.metrics.IngestRejected.WithLabelValues("request").Inc()
		}
		return ErrMemoryLimit
	}
	if !r.budget.TryReserve(n, r.limit) {
		if r.metrics != nil {
			r.metrics.IngestRejected.WithLabelValues("busy").Inc()
		}
		return ErrOverloaded
	}
	r.bytes += n
	return nil
}

// 解码期间同时存在读缓冲、原文与解码后的值。分块传输随读取量增加预留。
func (r *Reservation) ReserveDecode(size, structures int64) error {
	return r.ensure(4096 + size*3 + structures)
}

func (r *Reservation) ensure(n int64) error {
	if n <= r.bytes {
		return nil
	}
	return r.grow(n - r.bytes)
}

// 把命令、规范化结果、路由索引和持久化参数计入占用。HTTP 解码预留可复用。
func (r *Reservation) reserveInputs(inputs []MessageInput) error {
	n := int64(4096 + len(inputs)*1536)
	for i := range inputs {
		m := &inputs[i]
		n += int64(len(m.Title) + len(m.Content) + len(m.URL) + len(m.Source) + len(m.RouteKey) + len(m.GroupKey) + len(m.IdempotencyKey))
		for _, xs := range [][]string{m.Tags, m.ChannelIDs} {
			n += int64(len(xs)) * 48
			for _, x := range xs {
				n += int64(len(x))
			}
		}
		n += int64(len(m.Metadata)) * 96
	}
	return r.ensure(n)
}
