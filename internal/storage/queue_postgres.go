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

// postgresCycle 按依赖关系划分往返。批内 SQL 仍按顺序独立执行，尤其不能把
// 锁消息和汇总合为同一语句，否则等待锁后看不到另一通道刚提交的投递状态。
func (s QueueStore) postgresCycle(ctx context.Context, items []queue.Completion, c *queueCycle) error {
	refill := c.req.Limit > 0
	if len(items) == 0 && !refill {
		return nil
	}
	var first pgx.Batch
	first.BeginTx(pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	for _, w := range s.completionWrites(items, refill) {
		q := first.Queue(postgres.Bind(w.query), w.args...)
		if w.missing != nil {
			q.Exec(func(tag pgconn.CommandTag) error {
				if tag.RowsAffected() != int64(len(items)) {
					return w.missing
				}
				return nil
			})
		}
	}
	var enabled, authorized bool
	if refill {
		// 必须在健康状态写回后验证熔断、执行组和配置版本。无授权时仍要提交原批结果。
		first.Queue(postgres.Bind(claimChannelSQL+" FOR SHARE"), c.channelArgs()...).QueryRow(func(row pgx.Row) error {
			err := row.Scan(&enabled)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			authorized = err == nil
			return err
		})
	}

	return postgres.WithConn(ctx, s.DB.Write, func(conn *pgx.Conn) error {
		results := conn.SendBatch(ctx, &first)
		tx := results.Tx()
		// 即使补领因热更新被取消也要释放事务，避免把持锁连接归还到池中。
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
		if authorized {
			if err := s.postgresClaim(ctx, tx, c, enabled); err != nil {
				return err
			}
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

func (s QueueStore) postgresClaim(ctx context.Context, tx pgx.Tx, c *queueCycle, enabled bool) error {
	now, args := s.claimArgs(c.req)
	rows, err := tx.Query(ctx, postgres.Bind(s.claimSQL(!enabled)), args...)
	if err != nil {
		return err
	}
	if err := c.readClaims(rows, now); err != nil {
		rows.Close()
		return err
	}
	if len(c.items) == 0 {
		return nil
	}
	// 策略读取和尝试记录依赖领取结果，彼此独立，任一失败均回滚整个事务。
	policies, attempts := c.attemptStatements()
	var batch pgx.Batch
	batch.Queue(postgres.Bind(policies.query), policies.args...).Query(func(rows pgx.Rows) error {
		return s.readPolicies(rows, c.items)
	})
	batch.Queue(postgres.Bind(attempts.query), attempts.args...)
	return tx.SendBatch(ctx, &batch).Close()
}
