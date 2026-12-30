package push

import (
	"context"
	"database/sql"
	"time"

	"github.com/luoye663/NotifyRelay/internal/storage"
)

type activity struct {
	device, transport, network, name, os, version string
	connected, last, offline                      int64
}

// 设备更换或上一连接延迟退出时，旧会话不能覆盖新设备的在线记录。
func (c *session) recordActivity(offline int64) {
	a := activity{c.device, c.transport, c.auth.Network, c.auth.Name, c.auth.Os, c.auth.Version,
		c.connected.Load(), c.last.Load(), offline}
	select {
	case c.service.activity <- a:
	default:
		// 状态统计拥堵不能阻塞消息和回执，实时在线状态仍从会话表读取。
		c.service.counts.WithLabelValues("activity_dropped").Inc()
	}
}

// 在连接风暴中合并写入，单批只保留每台设备的最新状态。
func (s *Service) batchActivity(ctx context.Context) {
	for first := range s.activity {
		batch := map[string]activity{first.device: first}
		timer := time.NewTimer(100 * time.Millisecond)
	collect:
		for len(batch) < 128 {
			select {
			case a, ok := <-s.activity:
				if !ok {
					break collect
				}
				if old := batch[a.device]; a.connected >= old.connected {
					batch[a.device] = a
				}
			case <-timer.C:
				break collect
			}
		}
		timer.Stop()
		err := storage.WithTx(ctx, s.db.Write, func(tx *sql.Tx) error {
			stmt, err := tx.PrepareContext(ctx, `UPDATE push_devices SET last_connected_ms=?,last_activity_ms=?,last_offline_ms=CASE WHEN CAST(? AS BIGINT)>0 THEN ? ELSE last_offline_ms END,
 last_transport=?,last_network=?,name=?,os=?,version=? WHERE id=? AND last_connected_ms<=?`)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for _, a := range batch {
				if _, err := stmt.ExecContext(ctx, a.connected, a.last, a.offline, a.offline, a.transport, a.network, a.name, a.os, a.version, a.device, a.connected); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			s.counts.WithLabelValues("activity_failed").Inc()
		}
		if s.onDevices != nil {
			s.onDevices(time.Now())
		}
	}
}

// SetOnDevices 只发布刷新信号，不通过 SSE 分发设备信息。
func (s *Service) SetOnDevices(fn func(time.Time)) { s.onDevices = fn }
