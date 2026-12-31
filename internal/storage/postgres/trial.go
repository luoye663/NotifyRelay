package postgres

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/luoye663/NotifyRelay/internal/config"
)

// Trial 由旧版本在停写备份后保存。实例 ID、连接目标和本次试运行标记共同限制允许恢复的数据库。
type Trial struct {
	Archive
	Token  string `json:"token"`
	Target string `json:"target"`
}

func target(opts config.Database) string {
	cfg, err := pgx.ParseConfig(opts.AdminURL())
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", cfg.Host, cfg.Port, cfg.Database))))
}

func NewTrial(opts config.Database, a Archive) Trial {
	var nonce [16]byte
	rand.Read(nonce[:])
	return Trial{Archive: a, Token: hex.EncodeToString(nonce[:]), Target: target(opts)}
}

func (t Trial) Matches(opts config.Database) bool {
	_, err := hex.DecodeString(t.Token)
	return opts.Driver == config.Postgres && t.Valid() && err == nil && len(t.Token) == 32 && !strings.HasPrefix(t.Generation, "trial:") &&
		t.Target != "" && t.Target == target(opts)
}

func (t Trial) Begin(ctx context.Context, tx *sql.Tx) error {
	result, err := tx.ExecContext(ctx, `UPDATE installation SET generation=?
        WHERE id=1 AND instance_id::text=? AND generation=? AND (SELECT max(version) FROM schema_migrations)=?`,
		"trial:"+t.Token, t.Instance, t.Generation, t.Version)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("PostgreSQL database changed since upgrade backup")
	}
	return nil
}

// 即使在数据库已提交、本地 state.json 尚未更新的间隙断电，也只能继续启用新版。
var ErrTrialCommitted = errors.New("PostgreSQL trial already committed")

func (t Trial) Commit(ctx context.Context, opts config.Database) error {
	if !t.Matches(opts) {
		return errors.New("PostgreSQL trial target changed")
	}
	pool, err := Connect(ctx, opts, true)
	if err != nil {
		return err
	}
	defer pool.Close()
	res, err := pool.ExecContext(ctx, `UPDATE installation SET generation=?
		WHERE id=1 AND instance_id::text=? AND generation=?`, "committed:"+t.Token, t.Instance, "trial:"+t.Token)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("PostgreSQL trial identity changed")
	}
	return nil
}

func (t Trial) quarantine() string {
	return pgx.Identifier{"notifyrelay_failed_" + t.Token}.Sanitize()
}

func schemaExists(ctx context.Context, db reader, name string) (bool, error) {
	var exists bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pg_namespace WHERE nspname=?)", name).Scan(&exists)
	return exists, err
}

func (t Trial) state(ctx context.Context, db reader, schema string) (string, error) {
	var instance, generation string
	err := db.QueryRowContext(ctx, "SELECT instance_id::text,generation FROM "+schema+".installation WHERE id=1").Scan(&instance, &generation)
	if err != nil {
		return "", err
	}
	if instance != t.Instance {
		return "", errors.New("PostgreSQL installation identity mismatch")
	}
	return generation, nil
}

func (t Trial) isolate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 校验大归档可能耗时很长。改名之前再次锁定并核对试运行标记，避免覆盖已提交的新版。
	var generation string
	if err = tx.QueryRowContext(ctx, `SELECT generation FROM installation
		WHERE id=1 AND instance_id::text=? FOR UPDATE`, t.Instance).Scan(&generation); err != nil {
		return err
	}
	if generation == "committed:"+t.Token {
		return ErrTrialCommitted
	}
	if generation != "trial:"+t.Token {
		return errors.New("PostgreSQL trial changed during recovery")
	}
	// 重命名会保留旧权限。撤销非所有者对隔离区的访问，与改名一起提交，
	// 既保留排障现场，也避免业务连接在恢复后读写失败版本的数据。
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT pg_get_userbyid(a.grantee)
		FROM pg_namespace n, aclexplode(n.nspacl) a
		WHERE n.nspname='notifyrelay' AND a.grantee NOT IN (0,n.nspowner)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	grantees := []string{"PUBLIC"}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return err
		}
		grantees = append(grantees, pgx.Identifier{name}.Sanitize())
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "REVOKE ALL ON SCHEMA notifyrelay FROM "+strings.Join(grantees, ",")); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "ALTER SCHEMA notifyrelay RENAME TO "+t.quarantine()); err != nil {
		return err
	}
	return tx.Commit()
}

// Recover 只处理未提交的升级日志。旧标记表示迁移未提交或已经恢复，试运行标记表示
// 新版已写入。仅当隔离区里有同一次试运行的标记，才允许在恢复中断后重建空 schema。
func (t Trial) Recover(ctx context.Context, opts config.Database, path string) error {
	if !t.Matches(opts) {
		return errors.New("PostgreSQL recovery target differs from the upgrade backup")
	}
	ctx, cancel := context.WithTimeout(ctx, RestoreTimeout)
	defer cancel()
	ctx, release, err := Guard(ctx, opts)
	if err != nil {
		return err
	}
	defer release()
	db, err := Connect(ctx, opts, true)
	if err != nil {
		return err
	}
	defer db.Close()
	major, err := serverMajor(ctx, db)
	if err != nil || major != t.Major {
		return errors.New("PostgreSQL server version changed during upgrade")
	}

	live, err := schemaExists(ctx, db, Schema)
	if err != nil {
		return err
	}
	if live {
		generation, err := t.state(ctx, db, Schema)
		if err != nil {
			return err
		}
		if generation == "committed:"+t.Token {
			return ErrTrialCommitted
		}
		if generation == t.Generation {
			// 只有实际还原过的库才需要重做计数和授权。迁移事务未提交时快速回到旧版。
			restored, err := schemaExists(ctx, db, "notifyrelay_failed_"+t.Token)
			if err != nil {
				return err
			}
			if restored {
				return t.validate(ctx, db, opts)
			}
			var version int
			if err = db.QueryRowContext(ctx, "SELECT max(version) FROM schema_migrations").Scan(&version); err != nil || version != t.Version {
				return errors.New("PostgreSQL schema version changed since upgrade backup")
			}
			return nil
		}
		if generation != "trial:"+t.Token {
			return errors.New("PostgreSQL trial is no longer eligible for rollback")
		}
	} else {
		generation, err := t.state(ctx, db, t.quarantine())
		if err != nil || generation != "trial:"+t.Token {
			return errors.New("no matching PostgreSQL recovery schema")
		}
	}
	if err = CheckTools(ctx, major); err != nil {
		return err
	}
	// 摘要只取自升级日志。恢复读取同一已校验的文件描述符，拒绝路径替换。
	f, err := verifiedFile(ctx, path, t.Archive)
	if err != nil {
		return err
	}
	defer f.Close()
	if live {
		// 故障版本独立保留，不使用 DROP CASCADE，避免删除应用之外的依赖对象。
		if err = t.isolate(ctx, db); err != nil {
			return err
		}
	}
	if err = restore(ctx, opts, filepath.Dir(path), f); err != nil {
		return err
	}
	return t.validate(ctx, db, opts)
}

func (t Trial) validate(ctx context.Context, db *sql.DB, opts config.Database) error {
	current, err := snapshot(ctx, db)
	if err != nil {
		return err
	}
	if current != t.Snapshot {
		return errors.New("restored PostgreSQL identity, schema version or row counts differ from the backup")
	}
	// pg_dump 不携带环境相关的角色授权。授权后用业务账号核对恢复结果。
	runtime, err := Connect(ctx, opts, false)
	if err != nil {
		return err
	}
	defer runtime.Close()
	var role string
	if err = runtime.QueryRowContext(ctx, "SELECT current_user").Scan(&role); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = GrantRuntime(ctx, tx, role); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	var valid bool
	if err = runtime.QueryRowContext(ctx, `SELECT (SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1)
       = (SELECT count(*) FROM deliveries WHERE status IN ('pending','retry'))`).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return errors.New("restored PostgreSQL queue count is inconsistent")
	}
	return nil
}
