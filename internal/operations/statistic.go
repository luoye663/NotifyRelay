package operations

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
)

const statisticTTL = time.Minute

// Sample 返回服务端实际采样时间和剩余有效期，避免控制台依赖客户端时钟。
type Sample struct {
	SampledAtMS    int64 `json:"sampled_at_ms"`
	RefreshAfterMS int64 `json:"refresh_after_ms"`
}

type sampleCall[T any] struct {
	at    time.Time
	done  chan struct{}
	value T
	err   error
}

// Statistic 每个统计维度只保留一次结果。同一轮调用共享查询，耗时从开始采样算起。
// 返回值中的集合只供读取，写入限额和明细查询不经过这里。
type Statistic[T any] struct {
	mu      sync.Mutex
	current *sampleCall[T]
}

func (s *Statistic[T]) Get(ctx context.Context, source clock.Clock, load func(context.Context, time.Time) (T, error)) (T, Sample, error) {
	for {
		s.mu.Lock()
		now := source.Now()
		c := s.current
		if c != nil {
			select {
			case <-c.done:
				if now.Before(c.at) || now.Sub(c.at) >= statisticTTL {
					c = nil
				}
			default:
			}
		}
		if c == nil {
			c = &sampleCall[T]{at: now, done: make(chan struct{})}
			s.current = c
			s.mu.Unlock()
			c.value, c.err = load(ctx, now)
			s.mu.Lock()
			if c.err != nil && s.current == c {
				s.current = nil
			}
			close(c.done)
			s.mu.Unlock()
		} else {
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				var zero T
				return zero, Sample{}, ctx.Err()
			case <-c.done:
			}
			// 发起查询的浏览器已离开，其余仍在线的请求可以重新发起一次查询。
			if ctx.Err() == nil && (errors.Is(c.err, context.Canceled) || errors.Is(c.err, context.DeadlineExceeded)) {
				continue
			}
		}
		remaining := max(0, statisticTTL-max(0, source.Now().Sub(c.at)))
		return c.value, Sample{SampledAtMS: c.at.UnixMilli(), RefreshAfterMS: remaining.Milliseconds()}, c.err
	}
}

func (s *Statistic[T]) Invalidate() {
	s.mu.Lock()
	s.current = nil
	s.mu.Unlock()
}
