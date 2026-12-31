package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/luoye663/NotifyRelay/internal/config"
)

// Archive 会同时写入备份清单和升级日志。自动回退只信任日志中记录的那一份归档。
type Archive struct {
	Major  int    `json:"postgres_major"`
	SHA256 string `json:"sha256"`
	Snapshot
}

type Snapshot struct {
	Instance   string `json:"instance_id"`
	Generation string `json:"generation"`
	Version    int    `json:"schema_version"`
	Messages   int64  `json:"messages"`
	Deliveries int64  `json:"deliveries"`
	Inbox      int64  `json:"inbox"`
}

type reader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func serverMajor(ctx context.Context, db reader) (int, error) {
	var major int
	err := db.QueryRowContext(ctx, "SELECT current_setting('server_version_num')::int / 10000").Scan(&major)
	return major, err
}

func Prerequisites(ctx context.Context, db *sql.DB) error {
	major, err := serverMajor(ctx, db)
	if err != nil {
		return err
	}
	return CheckTools(ctx, major)
}

func snapshot(ctx context.Context, db reader) (Snapshot, error) {
	var s Snapshot
	err := db.QueryRowContext(ctx, `SELECT instance_id::text, generation,
        (SELECT max(version) FROM schema_migrations), (SELECT count(*) FROM messages),
        (SELECT count(*) FROM deliveries), (SELECT count(*) FROM push_inbox)
        FROM installation WHERE id=1`).Scan(&s.Instance, &s.Generation, &s.Version, &s.Messages, &s.Deliveries, &s.Inbox)
	return s, err
}

// 导出的快照使清单中的计数和 pg_dump 在持续写入时也对应同一时点。
func export(ctx context.Context, opts config.Database, dir string, f *os.File) (Archive, error) {
	var a Archive
	pool, err := Connect(ctx, opts, true)
	if err != nil {
		return a, err
	}
	defer pool.Close()
	if a.Major, err = serverMajor(ctx, pool); err != nil {
		return a, err
	}
	if err = CheckTools(ctx, a.Major); err != nil {
		return a, err
	}
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return a, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET LOCAL idle_in_transaction_session_timeout=0"); err != nil {
		return a, err
	}
	var id string
	if err = tx.QueryRowContext(ctx, "SELECT pg_export_snapshot()").Scan(&id); err != nil {
		return a, err
	}
	if a.Snapshot, err = snapshot(ctx, tx); err != nil {
		return a, err
	}
	if err = dump(ctx, opts, dir, id, f); err != nil {
		return a, err
	}
	return a, tx.Commit()
}

func CreateArchive(ctx context.Context, opts config.Database, path string) error {
	ctx, cancel := context.WithTimeout(ctx, BackupTimeout)
	defer cancel()
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".pgdump-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	a, err := export(ctx, opts, dir, f)
	if err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if a.SHA256, err = verifyStream(ctx, f); err != nil {
		return err
	}
	meta, err := os.CreateTemp(dir, ".manifest-")
	if err != nil {
		return err
	}
	defer os.Remove(meta.Name())
	if err = errors.Join(json.NewEncoder(meta).Encode(a), meta.Sync(), meta.Close()); err != nil {
		return err
	}

	// 同目录硬链接以排他方式发布，完整归档和清单落盘后列表才可见。不可覆盖同名文件或符号链接。
	if err = os.Link(meta.Name(), path+".json"); err != nil {
		return err
	}
	if err = os.Link(f.Name(), path); err != nil {
		_ = os.Remove(path + ".json")
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

// pg_restore --list 只会检查目录。生成 SQL 到空输出会读取并解压所有数据块，不连接数据库执行。
func verifyStream(ctx context.Context, f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	cmd := tool(ctx, "pg_restore", "--format=custom", "--exit-on-error", "--file=-")
	cmd.Stdin = io.TeeReader(f, h)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("cannot decode PostgreSQL archive with pg_restore")
	}
	// 某些版本在读完最后一个数据块后直接退出。摘要必须覆盖整个文件。
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func openRegular(path string) (*os.File, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return nil, errors.New("backup path must not traverse symlinks")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("backup must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		f.Close()
		return nil, errors.New("backup changed while opening")
	}
	return f, nil
}

func ReadManifest(path string) (Archive, error) {
	var a Archive
	f, err := openRegular(path + ".json")
	if err != nil {
		return a, fmt.Errorf("open backup manifest: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &a) != nil || !a.Valid() {
		return Archive{}, errors.New("invalid PostgreSQL backup manifest")
	}
	return a, nil
}

func (a Archive) Valid() bool {
	_, err := hex.DecodeString(a.SHA256)
	return err == nil && len(a.SHA256) == 64 && a.Major >= 16 && a.Version > 0 && a.Instance != "" && a.Deliveries >= 0 && a.Messages >= 0 && a.Inbox >= 0
}

func verifiedFile(ctx context.Context, path string, a Archive) (*os.File, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	digest, err := verifyStream(ctx, f)
	if err != nil || digest != a.SHA256 {
		f.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("PostgreSQL backup SHA-256 mismatch")
	}
	return f, nil
}

func Verify(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, BackupTimeout)
	defer cancel()
	a, err := ReadManifest(path)
	if err != nil {
		return err
	}
	f, err := verifiedFile(ctx, path, a)
	if err != nil {
		return err
	}
	return f.Close()
}
