package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

var (
	pgClaimChannel = postgres.Bind(claimChannelSQL + " FOR SHARE")
	// 投递与通道待领计数由同一事务更新。写回后计数为零，省去空补领的一轮往返。
	// 首次领取仍直接检查投递，写回与新任务入队交错时，由入队通知再次唤醒。
	pgRefillChannel = postgres.Bind(claimChannelSQL + `
	    AND (SELECT pending_retry_count FROM channel_queue_counts WHERE channel_id=?1)>0 FOR SHARE`)
)

// 计数与投递同事务更新。先排除空通道，再在同一快照中核对通道配置和任务时效。
// LATERAL 配合 LIMIT 1 逐个查通道主键，避免新库统计不足时扫描所有空通道。
func postgresDiscoverySQL(check string) string {
	return postgres.Bind(`SELECT c.id FROM channel_queue_counts q
	    CROSS JOIN LATERAL (SELECT c.id,c.enabled FROM channels c
	        WHERE c.id=q.channel_id AND ` + discoveryActive + ` LIMIT 1) c
	    WHERE q.pending_retry_count>0 AND ` + check)
}

// postgresCycle 按依赖关系划分往返。批内 SQL 仍按顺序独立执行，尤其不能把
// 锁消息和汇总合为同一语句，否则等待锁后看不到另一通道刚提交的投递状态。
func (s QueueStore) postgresCycle(ctx context.Context, items []queue.Completion, c *queueCycle) error {
	refill := c.req.Limit > 0
	if len(items) == 0 && !refill {
		return nil
	}
	var first pgx.Batch
	first.BeginTx(pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	appendPGQueueWrites(&first, s.completionWrites(items, refill), len(items))
	var enabled, authorized bool
	if refill {
		// 必须在健康状态写回后验证熔断、执行组和配置版本。无授权时仍要提交原批结果。
		query := pgClaimChannel
		if len(items) > 0 {
			query = pgRefillChannel
		}
		first.Queue(query, c.channelArgs()...).QueryRow(func(row pgx.Row) error {
			err := row.Scan(&enabled)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			authorized = err == nil
			return err
		})
	}

	return s.postgresQueueTx(ctx, &first, func(tx pgx.Tx) error {
		if !authorized {
			return nil
		}
		return s.postgresClaim(ctx, tx, c, enabled)
	})
}

func appendPGQueueWrites(batch *pgx.Batch, writes []queueStatement, count int) {
	for _, w := range writes {
		q := batch.Queue(postgres.Bind(w.query), w.args...)
		if w.missing != nil {
			q.Exec(func(tag pgconn.CommandTag) error {
				if tag.RowsAffected() != int64(count) {
					return w.missing
				}
				return nil
			})
		}
	}
}

// 第一批包含 BEGIN 与取消投递。直接返回关联消息，省去按投递 ID 反查。
// 第二批顺序执行消息加锁、汇总，继续使用两个独立快照。
func (s QueueStore) postgresExpire(ctx context.Context, ms int64) (int, error) {
	var first pgx.Batch
	first.BeginTx(pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	// 计数触发器先于消息汇总执行，与其他事务交叉等锁时让清理先退避。
	first.Queue("SET LOCAL lock_timeout = '100ms'")
	ids := make([]string, 0, queue.ExpiryBatchSize)
	first.Queue(s.DB.queueQueries.expire, ms, ms, ms, queue.ExpiryBatchSize).Query(func(rows pgx.Rows) error {
		var id string
		for rows.Next() {
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	err := s.postgresQueueTx(ctx, &first, func(tx pgx.Tx) error {
		if len(ids) == 0 {
			return nil
		}
		var second pgx.Batch
		second.Queue(pgLockClaimedMessages, ids)
		second.Queue(pgReconcileClaimedMessages, ms, ids)
		return tx.SendBatch(ctx, &second).Close()
	})
	if err != nil {
		return 0, err
	}
	// 多个通道可能关联同一消息，返回取消的投递数。消息去重由汇总语句完成。
	return len(ids), nil
}

// first 以 BeginTx 起始。校验整批结果后才执行依赖这些结果的语句，最后单独
// 确认提交。应答丢失时返回 ErrCommitUnknown，禁止直接重放未确认的写回。
func (s QueueStore) postgresQueueTx(ctx context.Context, first *pgx.Batch, follow func(pgx.Tx) error) error {
	return postgres.WithConn(ctx, s.DB.Write, func(conn *pgx.Conn) error {
		results := conn.SendBatch(ctx, first)
		tx := results.Tx()
		// 调度上下文可能已取消，用独立的超时释放事务，避免把持锁连接归还到池中。
		defer func() {
			if conn.IsClosed() || conn.PgConn().TxStatus() == 'I' {
				return
			}
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = tx.Rollback(cleanup)
		}()
		if err := results.Close(); err != nil {
			return err
		}
		if err := follow(tx); err != nil {
			return err
		}
		// 批量语句可能已全部执行，但行数或策略仍可能校验失败，不能提前发送 COMMIT。
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			if errors.Is(err, pgx.ErrTxCommitRollback) || pgconn.SafeToRetry(err) {
				return err
			}
			return fmt.Errorf("%w: %w", queue.ErrCommitUnknown, err)
		}
		return nil
	})
}

func postgresCompletionSQL(q completionSQL, n int) completionSQL {
	q.delivery = postgres.Bind(q.delivery)
	q.attempt = postgres.Bind(q.attempt)
	q.lock = postgres.Bind(pgMessageLock(n))
	q.reconcile = postgres.Bind(q.reconcile)
	return q
}

// 新库预热时，PostgreSQL 可能选择每批扫描所有运行中尝试再做哈希连接。
// OFFSET 0 保留相关子查询的边界，按本批投递逐个查 idx_attempts_running 并核对租约。
// 上一条语句已锁定投递，恢复和取消也先锁投递。ctid 仅在本条更新内有效。
const pgAttemptBatch = `FROM b CROSS JOIN LATERAL (
    SELECT a.ctid AS tid FROM delivery_attempts a
    WHERE a.delivery_id=b.did AND a.lease_token=b.token AND a.outcome='running' OFFSET 0
) AS target WHERE delivery_attempts.ctid=target.tid`

func appendPGMessageWrites(writes []queueStatement, ids []string, latest int64) []queueStatement {
	if len(ids) == 1 {
		// 单条写回直接按主键定位，省去数组展开和去重。该消息仍可能关联
		// 其他通道或重放记录，必须等拿到锁后再汇总所有投递。
		return append(writes,
			queueStatement{query: `SELECT id FROM messages WHERE id=$1 FOR NO KEY UPDATE`, args: []any{ids[0]}},
			queueStatement{query: `UPDATE messages SET status=` + messageStatus + `,updated_at_ms=$1 WHERE id=$2`, args: []any{latest, ids[0]}})
	}
	return append(writes, queueStatement{query: pgLockClaimedMessages, args: []any{ids}},
		queueStatement{query: pgReconcileClaimedMessages, args: []any{latest, ids}})
}

// 两处 unnest 都通过非相关子查询在执行时取数组，让行数估算不随批量大小变化，
// 避免小批次的加锁和汇总每次都生成自定义计划。
// 按数据库排序去重，逐个主键取锁。加锁和汇总必须是两条语句，确保等待并发
// 通道释放消息锁后，汇总使用新的 READ COMMITTED 快照。
const pgLockClaimedMessages = `SELECT m.id
 FROM (SELECT DISTINCT unnest((SELECT $1::text[])) AS mid ORDER BY mid) AS b
 CROSS JOIN LATERAL (SELECT id FROM messages WHERE id=b.mid FOR NO KEY UPDATE) AS m`

// 从去重后的消息 ID 出发，逐个查主键。先构造地址数组再做 ANY 匹配时，
// 空表上缓存的计划可能在表增长后仍扫描整张消息表。上一步已锁住消息，
// 定位和更新之间不会换行版本，物理地址 ctid 仅在本条语句内使用。
const pgReconcileClaimedMessages = `UPDATE messages SET status=` + messageStatus + `,updated_at_ms=$1
 FROM (SELECT DISTINCT unnest((SELECT $2::text[])) AS mid) b
 CROSS JOIN LATERAL (SELECT x.ctid AS tid FROM messages x WHERE x.id=b.mid LIMIT 1) t
 WHERE messages.ctid=t.tid`

// 相邻投递通常使用同一个策略。首行和策略切换时下发完整 JSON，后续行沿用已校验的内容。
func postgresClaimSQL(claim string) string {
	return postgres.Bind(`WITH claimed AS (` + claim + `),
 numbered AS MATERIALIZED (SELECT claimed.*,row_number() OVER () AS pos FROM claimed),
 started AS (
   INSERT INTO delivery_attempts(agent_id,id,delivery_id,attempt_no,lease_token,started_at_ms,outcome,created_at_ms)
   SELECT coalesce((?6::text[])[pos],''),id||':'||attempt_count,id,attempt_count,lease_token,?1,'running',?1
   FROM numbered
 )
 SELECT n.id,n.message_id,n.channel_id,n.kind,n.provider_type_snapshot,n.rendered_payload_json,
        n.lease_token,n.attempt_count,n.max_attempts,n.lease_until_ms,n.retry_policy_id,
        CASE WHEN n.retry_policy_id=lag(n.retry_policy_id) OVER (ORDER BY n.pos) THEN '' ELSE p.policy_json END
 FROM numbered n LEFT JOIN retry_policies p ON p.id=n.retry_policy_id ORDER BY n.pos`)
}

// 通道锁和健康检查返回后才取当前时间。领取、写尝试和读取策略同一次往返，
// MATERIALIZED 固定本批的序号，落库的 Agent 与外层按序绑定的执行器严格对应。
// 策略缺失或无法解析时整批回滚，不能用内连接静默漏掉已领取的投递。
func (s QueueStore) postgresClaim(ctx context.Context, tx pgx.Tx, c *queueCycle, enabled bool) error {
	now, args := s.claimArgs(c.req)
	query := s.DB.queueQueries.claim
	if !enabled {
		query = s.DB.queueQueries.testClaim
	}
	rows, err := tx.Query(ctx, query, append(args, c.req.AgentIDs)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	return s.readClaims(c, rows, now)
}
