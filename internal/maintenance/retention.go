package maintenance

import (
	"context"
	"encoding/json"
	"math"
	"time"
)

const (
	retentionPage   = 256
	messageTerminal = `status IN ('completed','cancelled','no_route','aggregated','failed','partial')`
	bucketTerminal  = `status IN ('flushed','cancelled')`
)

// SetIngestDepth 在启动前接入前台写入队列的深度。
func (s *Service) SetIngestDepth(depth func() int) { s.ingestDepth = depth }

func (s *Service) retentionLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.RunRetentionOnce(ctx); err != nil && ctx.Err() == nil {
				s.logger.Warn("retention cleanup failed", "component", "maintenance", "error_code", "RETENTION_FAILED")
			}
		}
	}
}

// 两次删除之间不持有连接。前台正在写入或刚刚等待过连接时，缩短下一笔事务并让出写锁。
func (s *Service) retentionLimit(ctx context.Context, waits *int64) (int, error) {
	stats := s.db.Write.Stats()
	contended := stats.WaitCount > *waits || (stats.MaxOpenConnections > 0 && stats.InUse >= stats.MaxOpenConnections)
	*waits = stats.WaitCount
	if !contended && (s.ingestDepth == nil || s.ingestDepth() == 0) {
		return retentionPage, ctx.Err()
	}
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-time.After(20 * time.Millisecond):
		return 32, nil
	}
}

type historyTable struct {
	table, terminal, eligible string
	args                      []any
}

// 只读连接按终态部分索引选出有界的一页。游标跟随检查过的最后一行，
// 被重放、未读设备或摘要保护的旧记录在同一轮不会反复占据页首。
func (s *Service) pruneHistory(ctx context.Context, table historyTable, before int64, waits *int64) (int, error) {
	page := `SELECT id,updated_at_ms FROM ` + table.table + ` WHERE ` + table.terminal + `
 AND updated_at_ms<? AND (updated_at_ms,id)>(?,?) ORDER BY updated_at_ms,id LIMIT ?`
	total := 0
	at, last := int64(math.MinInt64), ""
	// 大部分定时清理找不到到期记录，第一页有候选时再分配缓冲和构造删除语句。
	var keys []string
	var remove string
	var args []any
	for {
		limit, err := s.retentionLimit(ctx, waits)
		if err != nil {
			return total, err
		}
		rows, err := s.db.Read.QueryContext(ctx, page, before, at, last, limit)
		if err != nil {
			return total, err
		}
		keys = keys[:0]
		for rows.Next() {
			if err := rows.Scan(&last, &at); err != nil {
				rows.Close()
				return total, err
			}
			if keys == nil {
				keys = make([]string, 0, retentionPage)
			}
			keys = append(keys, last)
		}
		if err := rows.Err(); err != nil {
			return total, err
		}
		if len(keys) == 0 {
			return total, nil
		}
		if remove == "" {
			// 两次查询间可能发生重放或状态更新。删除语句按主键重查资格，并跳过
			// PostgreSQL 中已被重放事务外键锁保护的消息，不等待后再按旧快照级联删除。
			ids := s.db.LockedIDs(`SELECT t.id FROM ` + table.table + ` t WHERE t.id IN
 (SELECT value FROM ` + s.db.JSONEach() + `(?)) AND ` + table.terminal + ` AND ` + table.eligible)
			remove = `DELETE FROM ` + table.table + ` WHERE id IN (` + ids + `)`
			args = append([]any{nil}, table.args...)
		}
		raw, err := json.Marshal(keys)
		if err != nil {
			return total, err
		}
		args[0] = string(raw)
		result, err := s.db.Write.ExecContext(ctx, remove, args...)
		if err != nil {
			return total, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return total, err
		}
		total += int(n)
		if len(keys) < limit {
			return total, nil
		}
	}
}

func (s *Service) RunRetentionOnce(ctx context.Context) (int, error) {
	settings, err := s.settings(ctx)
	if err != nil {
		return 0, err
	}
	now := s.clock.Now()
	completed := now.AddDate(0, 0, -settings.CompletedDays).UnixMilli()
	dead := now.AddDate(0, 0, -settings.DeadDays).UnixMilli()
	before := max(completed, dead)
	waits := s.db.Write.Stats().WaitCount
	// 先解除已结束摘要对输出消息和样本的引用。包含死信的摘要按死信保留期清理。
	_, err = s.pruneHistory(ctx, historyTable{"digest_buckets", bucketTerminal, `
 NOT EXISTS (SELECT 1 FROM deliveries d WHERE d.message_id=t.output_message_id AND d.status IN ('pending','retry','processing'))
 AND t.updated_at_ms < CASE WHEN EXISTS (SELECT 1 FROM deliveries d WHERE d.message_id=t.output_message_id AND d.status='dead')
                             THEN CAST(? AS BIGINT) ELSE CAST(? AS BIGINT) END`, []any{dead, completed}}, before, &waits)
	if err != nil {
		return 0, err
	}
	total, err := s.pruneHistory(ctx, historyTable{"messages", messageTerminal, `
 t.updated_at_ms < CASE WHEN t.status IN ('failed','partial') AND EXISTS (SELECT 1 FROM deliveries d WHERE d.message_id=t.id AND d.status='dead')
                        THEN CAST(? AS BIGINT) ELSE CAST(? AS BIGINT) END
 AND NOT EXISTS (SELECT 1 FROM deliveries d WHERE d.message_id=t.id AND d.status IN ('pending','retry','processing'))
 AND NOT EXISTS (SELECT 1 FROM deliveries d JOIN push_inbox i ON i.delivery_id=d.id
                  WHERE d.message_id=t.id AND i.cancelled=0 AND i.ack_ms IS NULL AND i.expires_ms>?)
 AND NOT EXISTS (SELECT 1 FROM message_digest_targets dt WHERE dt.message_id=t.id)
 AND NOT EXISTS (SELECT 1 FROM digest_bucket_items i WHERE i.message_id=t.id)
 AND NOT EXISTS (SELECT 1 FROM digest_buckets b WHERE b.output_message_id=t.id)`, []any{dead, completed, now.UnixMilli()}}, before, &waits)
	if err != nil {
		return total, err
	}

	// 其他表同样限制每笔删除的规模，避免一次性清空大量审计记录。
	for _, job := range []struct {
		table, filter string
		args          []any
	}{
		{"push_devices", "pair_until_ms<=?", []any{now.UnixMilli()}},
		{"audit_logs", "created_at_ms<? ORDER BY created_at_ms", []any{now.AddDate(0, 0, -settings.AuditDays).UnixMilli()}},
		{"retry_policies", `active=0 AND NOT EXISTS (SELECT 1 FROM deliveries d WHERE d.retry_policy_id=retry_policies.id)`, nil},
		{"admin_sessions", "expires_at_ms<=? ORDER BY expires_at_ms", []any{now.UnixMilli()}},
	} {
		ids := s.db.LockedIDs(`SELECT id FROM ` + job.table + ` WHERE ` + job.filter + ` LIMIT ?`)
		query := `DELETE FROM ` + job.table + ` WHERE id IN (` + ids + `)`
		for {
			limit, err := s.retentionLimit(ctx, &waits)
			if err != nil {
				return total, err
			}
			result, err := s.db.Write.ExecContext(ctx, query, append(job.args, limit)...)
			if err != nil {
				return total, err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return total, err
			}
			if n < int64(limit) {
				break
			}
		}
	}
	return total, nil
}
