package push

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/storage"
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
		// 空闲时立即提交；繁忙时合并上一笔提交期间积累的窗口，不切分单条回执。
	collect:
		for size < 128 {
			select {
			case r, ok := <-s.pending:
				if !ok {
					break collect
				}
				group = append(group, r)
				size += len(r.ids)
			default:
				break collect
			}
		}
		s.persist(ctx, group)
	}
}

type inboxState struct {
	device               string
	at                   int64
	acked, read, changed bool
}

// 收件箱从空库增长时，展开 JSON 再做半连接的通用计划可能持续全表扫描。
// PostgreSQL 按字符串数组查唯一索引，SQLite 继续用单参数展开 ID。
func (s *Service) receiptIDs(ids []string) (string, any) {
	if s.db.Postgres() {
		return "delivery_id=ANY(?::text[])", ids
	}
	raw, _ := json.Marshal(ids)
	return "delivery_id IN (SELECT value FROM json_each(?))", string(raw)
}

// 先锁定这一批的归属和回执状态。SQLite 写事务为 IMMEDIATE；PostgreSQL
// 按相同的 ID 顺序锁行，提交前不会与解绑、过期清理交错。
func (s *Service) receiptStates(ctx context.Context, tx *sql.Tx, ids []string) (map[string]*inboxState, error) {
	filter, arg := s.receiptIDs(ids)
	query := `SELECT delivery_id,device_id,enqueued_ms,ack_ms IS NOT NULL,read_ms IS NOT NULL
 FROM push_inbox WHERE cancelled=0 AND ` + filter
	if s.db.Postgres() {
		query += " ORDER BY delivery_id FOR UPDATE"
	}
	rows, err := tx.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make(map[string]*inboxState, len(ids))
	for rows.Next() {
		var id string
		var st inboxState
		if err := rows.Scan(&id, &st.device, &st.at, &st.acked, &st.read); err != nil {
			return nil, err
		}
		states[id] = &st
	}
	return states, rows.Err()
}

func (s *Service) updateReceipts(ctx context.Context, tx *sql.Tx, ids []string, read bool, now int64) error {
	if len(ids) == 0 {
		return nil
	}
	filter, arg := s.receiptIDs(ids)
	result, err := tx.ExecContext(ctx, `UPDATE push_inbox SET ack_ms=coalesce(ack_ms,?),
 read_ms=CASE WHEN ? THEN coalesce(read_ms,?) ELSE read_ms END
 WHERE cancelled=0 AND `+filter, now, read, now, arg)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != int64(len(ids)) {
		return errors.New("push receipt state changed during update")
	}
	return nil
}

// 只确认持久化完成的批次。设备归属按请求校验，异常回执不拖累其他设备。
func (s *Service) persist(parent context.Context, group []receipt) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	failed := make([]bool, len(group))
	var ids []string
	for i, r := range group {
		if s.find(r.c.channel) != r.c {
			failed[i] = true
			continue
		}
		ids = append(ids, r.ids...)
	}
	var enqueued []int64
	changed := false
	var err error
	if len(ids) > 0 {
		err = storage.WithTx(ctx, s.db.Write, func(tx *sql.Tx) error {
			states, err := s.receiptStates(ctx, tx, ids)
			if err != nil {
				return err
			}
			// 按接收顺序应用 ACK 和已读。一帧必须整体验证通过才可推进状态，
			// 后续帧能观察到同批先前的 ACK，重复回执也只记录一次首次确认。
			for i, r := range group {
				if failed[i] {
					continue
				}
				for idx, id := range r.ids {
					st := states[id]
					if st == nil || st.device != r.c.device || (!st.acked && r.sent&(1<<idx) == 0) {
						failed[i] = true
						break
					}
				}
				if failed[i] {
					continue
				}
				for _, id := range r.ids {
					st := states[id]
					if !st.acked {
						enqueued = append(enqueued, st.at)
						st.acked, st.changed = true, true
					}
					if r.read && !st.read {
						st.read, st.changed = true, true
					}
				}
			}
			var ack, read []string
			for id, st := range states {
				if !st.changed {
					continue
				}
				if st.read {
					read = append(read, id)
				} else {
					ack = append(ack, id)
				}
			}
			changed = len(ack)+len(read) > 0
			now := time.Now().UnixMilli()
			if err := s.updateReceipts(ctx, tx, ack, false, now); err != nil {
				return err
			}
			return s.updateReceipts(ctx, tx, read, true, now)
		})
	}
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
