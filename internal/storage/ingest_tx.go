package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

// 两种后端共用查询、参数和结果校验。每一组语句只依赖上一组的结果。
type ingestSQL struct {
	bytes int
	query string
	args  []any
	scan  func(scanner) error
}

type ingestTx struct {
	db     *Database
	sqlite *sql.Tx
	pg     pgx.Tx
}

func (d *Database) ingestTx(ctx context.Context, reads []ingestSQL, fn func(ingestTx) error) error {
	if !d.Postgres() {
		// SQLite 只有一条写连接。必须在事务前向连接池申请可跨批复用的固定模板。
		for _, q := range ingestHotSQL {
			if _, err := d.prepareWrite(ctx, q); err != nil {
				return err
			}
		}
		return WithTx(ctx, d.Write, func(tx *sql.Tx) error {
			runner := ingestTx{db: d, sqlite: tx}
			if err := runner.run(ctx, reads); err != nil {
				return err
			}
			return fn(runner)
		})
	}
	return postgres.WithConn(ctx, d.Write, func(conn *pgx.Conn) error {
		var batch pgx.Batch
		batch.BeginTx(pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		// 锁与容量、幂等查询分属不同语句，等锁后按 READ COMMITTED 取得新快照。
		batch.Queue("SELECT pg_advisory_xact_lock(1744830022, $1)", int(ingestScope))
		enqueueIngest(&batch, reads)
		results := conn.SendBatch(ctx, &batch)
		tx := results.Tx()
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
		if err := fn(ingestTx{db: d, pg: tx}); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// 不将提交放进写入流水线。提交响应丢失时向上返回错误，禁止在库内自动重放。
		return tx.Commit(ctx)
	})
}

func enqueueIngest(batch *pgx.Batch, statements []ingestSQL) {
	for _, s := range statements {
		q := batch.Queue(postgres.Bind(s.query), s.args...)
		if s.scan != nil {
			q.Query(func(rows pgx.Rows) error {
				for rows.Next() {
					if err := s.scan(rows); err != nil {
						return err
					}
				}
				return rows.Err()
			})
		}
	}
}

func (tx ingestTx) run(ctx context.Context, statements []ingestSQL) error {
	if tx.pg != nil {
		// 多个大请求也要分段发送，限制协议编码缓冲。所有分段仍处于同一事务。
		for len(statements) > 0 {
			size, n := 0, 0
			for n < len(statements) && size < 2<<20 && n < 64 {
				size += statements[n].bytes
				for _, arg := range statements[n].args {
					if text, ok := arg.(string); ok {
						size += len(text)
					}
				}
				n++
			}
			var batch pgx.Batch
			enqueueIngest(&batch, statements[:n])
			if err := tx.pg.SendBatch(ctx, &batch).Close(); err != nil {
				return err
			}
			statements = statements[n:]
		}
		return nil
	}
	for _, s := range statements {
		if err := tx.sqliteStep(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

func (tx ingestTx) sqliteStep(ctx context.Context, s ingestSQL) error {
	var stmt *sql.Stmt
	if entry, ok := tx.db.writeStatements.Load(s.query); ok {
		stmt = tx.sqlite.StmtContext(ctx, entry.(*sql.Stmt))
		defer stmt.Close()
	}
	if s.scan == nil {
		var err error
		if stmt != nil {
			_, err = stmt.ExecContext(ctx, s.args...)
		} else {
			_, err = tx.sqlite.ExecContext(ctx, s.query, s.args...)
		}
		return err
	}
	var rows *sql.Rows
	var err error
	if stmt != nil {
		rows, err = stmt.QueryContext(ctx, s.args...)
	} else {
		rows, err = tx.sqlite.QueryContext(ctx, s.query, s.args...)
	}
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := s.scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// PostgreSQL 语句出错后只能先恢复保存点。恢复失败则必须整批回滚。
func (tx ingestTx) rollbackGroup(ctx context.Context, cause error) error {
	const query = "ROLLBACK TO SAVEPOINT ingest_commands"
	var err error
	if tx.pg != nil {
		_, err = tx.pg.Exec(ctx, query)
	} else {
		_, err = tx.sqlite.ExecContext(ctx, query)
	}
	if err != nil {
		return errors.Join(cause, err)
	}
	return nil
}
