package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// 及时释放 SQLite 写连接，也限制 PostgreSQL 每批占用的行锁。
const expiryBatchSize = 128

// 与两种数据库的部分索引保持一致。入队和重放时，有待投递任务的消息为 routed。
const expiringMessages = `m.expires_at_ms IS NOT NULL AND m.status IN ('accepted','routed')`

// IS TRUE 使状态只参与过滤。PostgreSQL 新库统计不足时，直接写 IN 会为每条
// 消息合并两个位图索引，重复读完整个待投递队列。这里只需按 message_id 探测。
const waitingDelivery = `(d.status IN ('pending','retry')) IS TRUE`

// NextPendingExpiry 全局查找下一次有效期，忽略只有在途任务的消息。
// 限定子查询只探测一行，避免无到期任务时从整个投递表开始扫描。
func (s QueueStore) NextPendingExpiry(ctx context.Context) (time.Time, bool, error) {
	var ms int64
	err := s.DB.Read.QueryRowContext(ctx, `SELECT m.expires_at_ms FROM messages m`+s.DB.index("idx_messages_expires")+`
	    WHERE `+expiringMessages+` AND (SELECT 1 FROM deliveries d
	        WHERE d.message_id=m.id AND `+waitingDelivery+` LIMIT 1) IS NOT NULL
	    ORDER BY m.expires_at_ms LIMIT 1`).Scan(&ms)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return fromMillis(ms), true, nil
}

func (s QueueStore) expiredCandidates() string {
	// 两种数据库都从到期时间索引出发，只取够一批。PostgreSQL 用相关子查询
	// 避免统计信息不足时，先对全部积压任务做哈希连接和排序。
	if s.DB.Postgres() {
		return `SELECT due.id FROM messages m CROSS JOIN LATERAL (
		    SELECT d.id FROM deliveries d WHERE d.message_id=m.id AND ` + waitingDelivery + `
		    FOR UPDATE SKIP LOCKED
		) due WHERE ` + expiringMessages + ` AND m.expires_at_ms<=? ORDER BY m.expires_at_ms LIMIT ?`
	}
	return `SELECT d.id FROM messages m INDEXED BY idx_messages_expires CROSS JOIN deliveries d ON d.message_id=m.id
	    WHERE ` + expiringMessages + ` AND m.expires_at_ms<=? AND ` + waitingDelivery + `
	    ORDER BY m.expires_at_ms LIMIT ?`
}

// ExpirePendingBatch 只取消未领取的任务。状态、队列计数和跨通道消息汇总一起提交。
func (s QueueStore) ExpirePendingBatch(ctx context.Context, now time.Time) (int, error) {
	ms := millis(now)
	var ids []any
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		idsQuery := s.expiredCandidates()
		filter := "id IN (" + idsQuery + ")"
		if s.DB.Postgres() {
			// 计数触发器先于消息汇总执行，与其他事务交叉等锁时让清理先退避。
			if _, err := tx.ExecContext(ctx, "SET LOCAL lock_timeout = '100ms'"); err != nil {
				return err
			}
			// 仅执行一次跳锁取数，按主键更新已加锁的任务。
			filter = "id=ANY(ARRAY(" + idsQuery + "))"
		}
		rows, err := tx.QueryContext(ctx, `UPDATE deliveries SET status='cancelled',completed_at_ms=?,
		    lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,last_error_code='MESSAGE_EXPIRED',
		    last_error_message='message expired',updated_at_ms=?
		    WHERE `+filter+` RETURNING id`, ms, ms, ms, expiryBatchSize)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil || len(ids) == 0 {
			return err
		}
		return s.DB.reconcileMessages(ctx, tx, ids, ms)
	})
	if err != nil {
		return 0, err
	}
	return len(ids), nil
}
