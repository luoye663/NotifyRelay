package queue

import "time"

func (m *Manager) signalExpiryChange() {
	select {
	case m.expiryWake <- struct{}{}:
	default:
	}
}

// 过期清理与在途租约恢复分别调度。通道禁用、熔断、节点离线均不影响清理。
func (m *Manager) expiryLoop() {
	const coalesce = 100 * time.Millisecond
	backoff := coalesce
	timer := time.NewTimer(0)
	defer timer.Stop()
	var wake <-chan struct{}
	var deadline time.Time
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-wake:
			// 合并连续入队通知，且不能推迟已经安排的到期时间。
			wake = nil
			timer.Reset(min(coalesce, time.Until(deadline)))
			continue
		case <-timer.C:
		}
		// 只合并查询开始前的通知。查询期间的提交需要触发下一次检查。
		select {
		case <-m.expiryWake:
		default:
		}
		delay, err := m.expirePending()
		wake = nil
		if err != nil {
			if m.ctx.Err() != nil {
				return
			}
			m.logger.Error("pending expiry failed", "component", "queue", "error", err)
			if m.metrics != nil {
				m.metrics.SchedulerRuns.WithLabelValues("queue", "expiry_error").Inc()
			}
			delay = backoff
			backoff = min(backoff*2, 5*time.Second)
		} else {
			backoff = coalesce
			if delay > coalesce {
				deadline = time.Now().Add(delay)
				wake = m.expiryWake
			}
		}
		timer.Reset(delay)
	}
}

func (m *Manager) expirePending() (time.Duration, error) {
	next, ok, err := m.store.NextPendingExpiry(m.ctx)
	if err != nil {
		return 0, err
	}
	now := m.clock.Now()
	// 每分钟对账一次，覆盖事件丢失和外部维护造成的调度变化。
	delay := time.Minute
	if ok {
		delay = min(delay, next.Sub(now))
	}
	if m.metrics != nil {
		m.metrics.QueueExpiryLag.Set(max(0, -delay.Seconds()))
	}
	if delay > 0 {
		return delay, nil
	}
	n, err := m.store.ExpirePendingBatch(m.ctx, now)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		// PostgreSQL 跳过锁定行或任务刚被其他操作取消时，避免空转。
		return 100 * time.Millisecond, nil
	}
	if m.metrics != nil {
		m.metrics.QueueExpired.Add(float64(n))
	}
	if m.onBatch != nil {
		m.onBatch(now)
	}
	return 0, nil
}
