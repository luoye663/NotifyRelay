package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

func (d *Database) Migrate(ctx context.Context) error {
	if !d.Postgres() {
		return Migrate(ctx, d.Write)
	}
	return d.migratePostgres(ctx, d.files(), nil)
}

// PostgreSQL 的结构变更、授权和试运行标记必须一起提交。进程被杀或提交应答丢失时，
// 启动器可直接检查数据库中的标记，不依赖子进程的退出码推断事务状态。
func (d *Database) migratePostgres(ctx context.Context, files fs.FS, trial *postgres.Trial) error {
	items, err := migrationFiles(files)
	if err != nil {
		return err
	}
	var role string
	if err = d.Read.QueryRowContext(ctx, "SELECT current_user").Scan(&role); err != nil {
		return err
	}
	db, err := postgres.Connect(ctx, d.Options, true)
	if err != nil {
		return err
	}
	defer db.Close()
	return WithTx(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1744830021, 1)"); err != nil {
			return err
		}
		if trial != nil {
			if err := trial.Begin(ctx, tx); err != nil {
				return err
			}
		}
		var owner sql.NullBool
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT nspowner=current_user::regrole FROM pg_namespace WHERE nspname='notifyrelay')`).Scan(&owner); err != nil {
			return err
		}
		if !owner.Valid {
			// 还原中断时仅剩隔离区。普通启动不能在这种情况下初始化空库。
			var interrupted bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_namespace WHERE starts_with(nspname,'notifyrelay_failed_'))`).Scan(&interrupted); err != nil {
				return err
			}
			if interrupted {
				return errors.New("PostgreSQL restore interrupted, resume with the original upgrade journal")
			}
			if _, err := tx.ExecContext(ctx, "CREATE SCHEMA notifyrelay"); err != nil {
				return fmt.Errorf("create notifyrelay schema: %w", err)
			}
		} else if !owner.Bool {
			return errors.New("the PostgreSQL maintenance role must own schema notifyrelay")
		}
		applied, err := appliedVersions(ctx, tx, true)
		if err != nil {
			return err
		}
		var pending []migrationFile
		for _, item := range items {
			if !applied[item.version] {
				pending = append(pending, item)
			}
			delete(applied, item.version)
		}
		for version := range applied {
			return fmt.Errorf("database contains unknown migration version %d", version)
		}
		for _, item := range pending {
			script, err := fs.ReadFile(files, item.filename)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, string(script)); err != nil {
				return fmt.Errorf("apply migration %s: %w", item.filename, err)
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(version,name,applied_at_ms) VALUES(?,?,?)", item.version, item.name, time.Now().UnixMilli()); err != nil {
				return err
			}
		}
		if trial == nil {
			// 普通启动使此前尚未开始的试运行失效。已提交试运行迁移时必须经原启动器处理。
			result, err := tx.ExecContext(ctx, `UPDATE installation SET generation=gen_random_uuid()::text
				WHERE id=1 AND generation NOT LIKE 'trial:%'`)
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return errors.New("PostgreSQL installation missing or upgrade trial pending")
			}
		}
		return postgres.GrantRuntime(ctx, tx, role)
	})
}

func (d *Database) postgresCheck(ctx context.Context, full bool) (Checks, error) {
	var c Checks
	if err := d.Read.QueryRowContext(ctx, "SHOW server_version").Scan(&c.PostgresVersion); err != nil {
		return c, err
	}
	if err := d.CheckReady(ctx); err != nil {
		return c, err
	}
	if full {
		// 同一条语句使用同一快照，在线检查时不把并发入队误报为计数损坏。
		var valid bool
		err := d.Read.QueryRowContext(ctx, `SELECT
            (SELECT count(*) FROM retry_policies WHERE active=1)=1
            AND EXISTS (SELECT 1 FROM push_tls_identity WHERE id=1)
            AND EXISTS (SELECT 1 FROM installation WHERE id=1)
            AND NOT EXISTS (
                SELECT 1 FROM channel_queue_counts c FULL JOIN (
                    SELECT channel_id,count(*) AS n FROM deliveries WHERE status IN ('pending','retry') GROUP BY channel_id
                ) d USING(channel_id) WHERE coalesce(c.pending_retry_count,0)<>coalesce(d.n,0)
            )
            AND NOT EXISTS (SELECT 1 FROM pg_index i JOIN pg_class t ON i.indrelid=t.oid
                WHERE t.relnamespace='notifyrelay'::regnamespace AND NOT i.indisvalid)`).Scan(&valid)
		if err != nil {
			return c, err
		}
		if !valid {
			return c, errors.New("PostgreSQL queue counts, policy, identity or indexes are inconsistent")
		}
	}
	c.Integrity = "ok"
	return c, nil
}
