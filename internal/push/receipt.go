package push

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/luoye663/NotifyRelay/internal/push/wire"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

type receipt struct {
	c    *session
	ids  []string
	read bool
	sent uint32
	seq  uint64
}

type receiptResult struct {
	seq uint64
	ids []string
	err error
}

func (s *Service) batchReceipts(ctx context.Context) {
	for first := range s.pending {
		group := []receipt{first}
		size := len(first.ids)
		timer := time.NewTimer(50 * time.Millisecond)
	collect:
		for size < 128 {
			select {
			case r, ok := <-s.pending:
				if !ok {
					break collect
				}
				group = append(group, r)
				size += len(r.ids)
			case <-timer.C:
				break collect
			}
		}
		timer.Stop()
		s.persist(ctx, group)
	}
}

// 只确认持久化完成的批次。设备归属按请求校验，异常回执不拖累其他设备。
func (s *Service) persist(parent context.Context, group []receipt) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	failed := make([]bool, len(group))
	var enqueued []int64
	changed := false
	err := storage.WithTx(ctx, s.db.Write, func(tx *sql.Tx) error {
		lookup, err := tx.PrepareContext(ctx, "SELECT enqueued_ms,ack_ms,read_ms FROM push_inbox WHERE delivery_id=? AND device_id=? AND cancelled=0")
		if err != nil {
			return err
		}
		defer lookup.Close()
		update, err := tx.PrepareContext(ctx, `UPDATE push_inbox SET ack_ms=coalesce(ack_ms,?),read_ms=CASE WHEN ? THEN coalesce(read_ms,?) ELSE read_ms END WHERE delivery_id=? AND device_id=?`)
		if err != nil {
			return err
		}
		defer update.Close()
		now := time.Now().UnixMilli()
		for i, r := range group {
			if s.find(r.c.channel) != r.c {
				failed[i] = true
				continue
			}
			var stamps []int64
			var updates uint32
			for idx, id := range r.ids {
				var at int64
				var ack, read sql.NullInt64
				err = lookup.QueryRowContext(ctx, id, r.c.device).Scan(&at, &ack, &read)
				if errors.Is(err, sql.ErrNoRows) {
					failed[i] = true
					break
				}
				if err != nil {
					return err
				}
				if !ack.Valid || (r.read && !read.Valid) {
					updates |= 1 << idx
				}
				if !ack.Valid {
					if r.sent&(1<<idx) == 0 {
						failed[i] = true
						break
					}
					stamps = append(stamps, at)
				}
			}
			if failed[i] {
				continue
			}
			for idx, id := range r.ids {
				if updates&(1<<idx) == 0 {
					continue
				}
				changed = true
				if _, err := update.ExecContext(ctx, now, r.read, now, id, r.c.device); err != nil {
					return err
				}
			}
			enqueued = append(enqueued, stamps...)
		}
		return nil
	})
	if err == nil {
		now := time.Now()
		if changed && s.onReceipts != nil {
			s.onReceipts(now)
		}
		for _, at := range enqueued {
			s.latency.Observe(now.Sub(time.UnixMilli(at)).Seconds())
		}
	} else {
		s.log.Error("push receipt commit failed", "error", err)
	}
	for i, r := range group {
		out := receiptResult{seq: r.seq, ids: r.ids, err: err}
		if failed[i] {
			out.err = wire.ErrFrame
		}
		// 会话最多提交 window 个未完成请求，缓冲区即使在断开后也能容纳所有剩余结果。
		r.c.receipts <- out
	}
}
