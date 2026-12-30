package storage

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
)

type expiredLease struct {
	id, message, token, state string
	available                 int64
}

// 获取候选后一直持有投递锁。恢复与普通写回互斥，尝试记录、通道计数和
// 消息状态与恢复结果一起提交。SQLite 的 IMMEDIATE 事务已持有写锁。
func (s QueueStore) RecoverExpired(ctx context.Context, now time.Time, limit int, backoff func(int, retrypolicy.Policy) time.Duration) (int, error) {
	ms := millis(now)
	var changes []expiredLease
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT d.id,d.message_id,d.lease_token,d.attempt_count,d.max_attempts,
			CASE WHEN m.expires_at_ms IS NOT NULL AND m.expires_at_ms<=? THEN 1 ELSE 0 END,rp.policy_json
			FROM deliveries d JOIN messages m ON m.id=d.message_id JOIN retry_policies rp ON rp.id=d.retry_policy_id
			WHERE d.status='processing' AND d.lease_until_ms<? ORDER BY d.lease_until_ms LIMIT ?`+s.DB.skipDeliveries(), ms, ms, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item expiredLease
			var attempt, maximum int
			var expired bool
			var raw string
			if err := rows.Scan(&item.id, &item.message, &item.token, &attempt, &maximum, &expired, &raw); err != nil {
				return err
			}
			policy, err := s.decodePolicy(raw)
			if err != nil {
				return err
			}
			item.available = ms
			switch {
			case expired:
				item.state = "cancelled"
			case attempt >= maximum:
				item.state = "dead"
			default:
				item.state = "retry"
				item.available = millis(now.Add(backoff(attempt, policy)))
			}
			changes = append(changes, item)
		}
		if err := rows.Err(); err != nil || len(changes) == 0 {
			return err
		}

		// 只拆分语句，不拆分事务。先完成全部投递和尝试写回，再按消息 ID
		// 加锁，避免跨批次反复获取同一把锁或逆序等待其他通道。
		size := 128
		if s.DB.Postgres() {
			size = 1000
		}
		for batch := range slices.Chunk(changes, size) {
			if err := s.recoverLeaseBatch(ctx, tx, batch, ms); err != nil {
				return err
			}
		}
		if s.DB.Postgres() {
			ids := make([]string, len(changes))
			for i := range changes {
				ids[i] = changes[i].message
			}
			if _, err := tx.ExecContext(ctx, pgLockClaimedMessages, ids); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, pgReconcileClaimedMessages, ms, ids)
			return err
		}
		ids := make([]any, len(changes))
		for i := range changes {
			ids[i] = changes[i].id
		}
		return s.DB.reconcileMessages(ctx, tx, ids, ms)
	})
	if err != nil {
		return 0, err
	}
	return len(changes), nil
}

func (s QueueStore) recoverLeaseBatch(ctx context.Context, tx *sql.Tx, items []expiredLease, ms int64) error {
	var rows, leases string
	var deliveries, attempts []any
	if s.DB.Postgres() {
		// 恢复器最多一次取 1,000 条。按列绑定能复用同一条预编译语句，
		// 无需展开数千个占位符，两个更新共用同一组 ID 和租约。
		keys, tokens := make([]string, len(items)), make([]string, len(items))
		states, times := make([]string, len(items)), make([]int64, len(items))
		for i := range items {
			keys[i], tokens[i], states[i], times[i] = items[i].id, items[i].token, items[i].state, items[i].available
		}
		rows = "SELECT * FROM unnest(?::text[],?::text[],?::text[],?::bigint[])"
		leases = "SELECT * FROM unnest(?::text[],?::text[])"
		deliveries, attempts = []any{ms, keys, tokens, states, times}, []any{ms, keys, tokens}
	} else {
		rows, leases = "VALUES "+valueRows("(?,?,?,?)", len(items)), "VALUES "+valueRows("(?,?)", len(items))
		deliveries = make([]any, 1, 1+4*len(items))
		attempts = make([]any, 1, 1+2*len(items))
		deliveries[0], attempts[0] = ms, ms
		for i := range items {
			item := &items[i]
			deliveries = append(deliveries, item.id, item.token, item.state, item.available)
			attempts = append(attempts, item.id, item.token)
		}
	}
	const now = `WITH t(ms) AS (VALUES(CAST(? AS BIGINT))), `
	result, err := tx.ExecContext(ctx, now+`b(did,token,state,available) AS (`+rows+`)
		UPDATE deliveries SET status=b.state,available_at_ms=b.available,
		    lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,
		    completed_at_ms=CASE WHEN b.state!='retry' THEN t.ms END,
		    last_error_code=CASE WHEN b.state='cancelled' THEN 'MESSAGE_EXPIRED' ELSE 'LEASE_EXPIRED' END,
		    last_error_message=CASE WHEN b.state='cancelled' THEN 'message expired' ELSE 'delivery lease expired' END,
		    updated_at_ms=t.ms
		FROM b,t WHERE id=b.did AND status='processing' AND lease_token=b.token AND lease_until_ms<t.ms`, deliveries...)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != int64(len(items)) {
		return queue.ErrStaleLease
	}
	_, err = tx.ExecContext(ctx, now+`b(did,token) AS (`+leases+`)
		UPDATE delivery_attempts SET finished_at_ms=t.ms,duration_ms=t.ms-started_at_ms,
		    outcome='abandoned',retryable=1,error_message='delivery lease expired',provider_code='LEASE_EXPIRED'
		FROM b,t WHERE delivery_id=b.did AND lease_token=b.token AND outcome='running'`, attempts...)
	return err
}
