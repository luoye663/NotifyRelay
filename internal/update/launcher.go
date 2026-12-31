package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

const RestartCode = 75
const baseEnv = "NOTIFYRELAY_LAUNCHER_VERSION"

var ErrRestart = errors.New("switch to staged release")

type journal struct {
	Active   string
	Previous string
	Trial    string
	Backup   string
	Postgres *postgres.Trial `json:",omitempty"`
	Result   string
	Reason   string
	Task     string
	Target   string
}

func mkdir(dir string) error {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.Lstat(dir)
	if e != nil || !f.IsDir() {
		return errors.New("Update path must be a local directory")
	}
	return nil
}

func syncDir(dir string) error {
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

func save(dir, name string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".journal-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), filepath.Join(dir, name)); e != nil {
		return e
	}
	return syncDir(dir)
}

func (j journal) backupExt() string {
	if j.Postgres != nil {
		return ".dump"
	}
	return ".db"
}

func load(dir string) (journal, error) {
	var j journal
	raw, e := os.ReadFile(filepath.Join(dir, "state.json"))
	if errors.Is(e, os.ErrNotExist) {
		return j, nil
	}
	if e != nil {
		return j, e
	}
	if json.Unmarshal(raw, &j) != nil || (j.Active != "" && !Stable(j.Active)) || (j.Trial != "" && !Newer(j.Trial, j.Active)) || (j.Backup != "" && (!filepath.IsLocal(j.Backup) || filepath.Base(j.Backup) != j.Backup || !strings.HasPrefix(j.Backup, "notifyrelay-") || filepath.Ext(j.Backup) != j.backupExt())) {
		return j, errors.New("Update state is corrupt. Automatic switching stopped")
	}
	return j, nil
}

// 版本目录最多两个。准备试运行时先淘汰更早的版本，当前成功版本始终可回退。
func prune(root, active, previous string) error {
	dir := filepath.Join(root, "versions")
	if err := mkdir(dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if Stable(entry.Name()) && entry.Name() != active && entry.Name() != previous {
			if err = os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return syncDir(dir)
}

func verified(dir, version string) (string, error) {
	for _, p := range []string{"", "update.json", "update.json.sig", "notifyd"} {
		info, e := os.Lstat(filepath.Join(dir, p))
		if e != nil || p == "" && !info.IsDir() || p != "" && !info.Mode().IsRegular() || strings.HasPrefix(p, "update.") && info.Size() > 64<<10 {
			return "", errors.New("Invalid update directory or file")
		}
	}
	body, e := os.ReadFile(filepath.Join(dir, "update.json"))
	if e != nil {
		return "", e
	}
	sig, e := os.ReadFile(filepath.Join(dir, "update.json.sig"))
	if e != nil {
		return "", e
	}
	asset, e := Verify(body, sig, version)
	if e != nil {
		return "", e
	}
	binary := filepath.Join(dir, "notifyd")
	hash, e := checksum(binary)
	if e != nil || hash != asset.BinarySHA256 {
		return "", errors.New("Executable SHA-256 verification failed")
	}
	return binary, nil
}

type launcher struct {
	root, dir, base string
	agent           bool
	database        config.Database
}

func (l launcher) program(version string) (string, error) {
	if version == buildinfo.Version {
		return l.base, nil
	}
	return verified(filepath.Join(l.root, "versions", version), version)
}

func (l launcher) backupPath(j journal) string { return filepath.Join(l.dir, "backups", j.Backup) }

func backupCommand(ctx context.Context, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, append([]string{"backup"}, args...)...)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// 旧进程完全退出后，用当前版本执行备份，防止基础镜像中的旧程序无法识别后续迁移。
func (l launcher) prepare(ctx context.Context, j journal, bin string) error {
	s := filepath.Join(l.root, "staging")
	p, e := staged(s)
	if e != nil || !Newer(p.Target, j.Active) {
		return errors.New("Pending update expired")
	}
	if _, e = verified(s, p.Target); e != nil {
		return e
	}
	if !l.agent {
		if e = mkdir(filepath.Join(l.dir, "backups")); e != nil {
			return e
		}
		now := time.Now().UTC()
		j.Postgres = nil
		ext := ".db"
		if l.database.Driver == config.Postgres {
			// 从停写到记录试运行信息期间也要防止第二个主服务或离线迁移写入。
			var release func()
			ctx, release, e = postgres.Guard(ctx, l.database)
			if e != nil {
				return e
			}
			defer release()
			ext = ".dump"
		}
		j.Backup = fmt.Sprintf("notifyrelay-%s-%09d%s", now.Format("20060102T150405"), now.Nanosecond(), ext)
		backupCtx, cancel := context.WithTimeout(ctx, postgres.BackupTimeout)
		defer cancel()
		if e = backupCommand(backupCtx, bin, "create", "--data-dir", l.dir, "--output", l.backupPath(j)); e != nil {
			return errors.New("Pre-upgrade backup failed")
		}
		if l.database.Driver == config.Postgres {
			a, err := postgres.ReadManifest(l.backupPath(j))
			if err != nil {
				return err
			}
			trial := postgres.NewTrial(l.database, a)
			if !trial.Matches(l.database) {
				return errors.New("Cannot identify PostgreSQL backup target")
			}
			j.Postgres = &trial
		}
		if e = syncDir(filepath.Join(l.dir, "backups")); e != nil {
			return e
		}
	}
	if e = prune(l.root, j.Active, ""); e != nil {
		return e
	}
	if e = os.Rename(s, filepath.Join(l.root, "versions", p.Target)); e != nil {
		return e
	}
	if e = syncDir(filepath.Join(l.root, "versions")); e != nil {
		return e
	}
	j.Task, j.Target, j.Trial, j.Previous, j.Result, j.Reason = p.Task, p.Target, p.Target, "", "restarting", ""
	return save(l.root, "state.json", j)
}

func (l launcher) rollback(ctx context.Context, j journal) error {
	if j.Trial == "" {
		return errors.New("No pending update to roll back")
	}
	if !l.agent && (l.database.Driver == config.Postgres) != (j.Postgres != nil) {
		return errors.New("Database backend changed during upgrade")
	}
	if !l.agent && j.Postgres != nil {
		if j.Backup == "" {
			return errors.New("Missing PostgreSQL backup")
		}
		if err := j.Postgres.Recover(ctx, l.database, l.backupPath(j)); err != nil {
			if errors.Is(err, postgres.ErrTrialCommitted) {
				return saveCommitted(l.root, j)
			}
			return err
		}
	} else if !l.agent {
		bin, e := l.program(j.Active)
		if e != nil {
			return e
		}
		if j.Backup == "" || backupCommand(ctx, bin, "verify", l.backupPath(j)) != nil {
			return errors.New("Backup verification failed. Manual recovery required")
		}
		// 使用独立副本原子替换主库。清除失败版本的 WAL，断电后仍可从原备份重试。
		db := filepath.Join(l.dir, "notifyrelay.db")
		in, e := os.Open(l.backupPath(j))
		if e != nil {
			return e
		}
		defer in.Close()
		f, e := os.CreateTemp(l.dir, ".restore-")
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		_, e = io.Copy(f, in)
		if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
			return e
		}
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if e = os.Remove(db + suffix); e != nil && !errors.Is(e, os.ErrNotExist) {
				return e
			}
		}
		if e = os.Rename(f.Name(), db); e != nil {
			return e
		}
		if e = syncDir(l.dir); e != nil {
			return e
		}
	}
	j.Trial, j.Result, j.Reason = "", "rolled_back", "Startup check failed. Previous version restored"
	if e := save(l.root, "state.json", j); e != nil {
		return e
	}
	return prune(l.root, j.Active, "")
}

// TrialDatabase 从本次升级日志取得期望的数据库身份。SQLite 仍使用原有整文件回退。
func TrialDatabase(dir string, opts config.Database) (*postgres.Trial, error) {
	if !InTrial() {
		return nil, nil
	}
	j, err := load(filepath.Join(dir, "updates"))
	if err != nil {
		return nil, err
	}
	if j.Trial != buildinfo.Version || (opts.Driver == config.Postgres) != (j.Postgres != nil) {
		return nil, errors.New("Trial database or version mismatch")
	}
	return j.Postgres, nil
}

func saveCommitted(root string, j journal) error {
	j.Previous, j.Active, j.Trial, j.Result = j.Active, j.Trial, "", "success"
	return save(root, "state.json", j)
}

// Commit 完成独立 Agent 的版本切换。
func Commit(dir string) error {
	return CommitDatabase(context.Background(), dir, config.Database{})
}

// CommitDatabase 在开放业务写入和投递前调用。先提交数据库标记，启动器可据此修复未写完的本地日志。
func CommitDatabase(ctx context.Context, dir string, opts config.Database) error {
	if os.Getenv("NOTIFYRELAY_TRIAL") != "1" {
		return nil
	}
	root := filepath.Join(dir, "updates")
	j, e := load(root)
	if e != nil {
		return e
	}
	if j.Trial != buildinfo.Version || (opts.Driver == config.Postgres) != (j.Postgres != nil) {
		return errors.New("Trial version or database mismatch")
	}
	if j.Postgres != nil {
		if e = j.Postgres.Commit(ctx, opts); e != nil {
			return e
		}
	}
	if e = saveCommitted(root, j); e != nil {
		return e
	}
	return os.Unsetenv("NOTIFYRELAY_TRIAL")
}

// 回退失败时保留恢复材料并停止业务，等待运维处理，避免 Docker 或 systemd 反复覆盖现场。
func holdRecovery(ctx context.Context, err error) error {
	fmt.Fprintln(os.Stderr, "Update rollback failed. Stop the service and check updates/state.json and backups:", err)
	<-ctx.Done()
	return nil
}

func TrialWatchdog() {
	if os.Getenv("NOTIFYRELAY_TRIAL") == "1" {
		time.AfterFunc(120*time.Second, func() {
			if os.Getenv("NOTIFYRELAY_TRIAL") == "1" {
				fmt.Fprintln(os.Stderr, "trial startup timed out")
				os.Exit(1)
			}
		})
	}
}

func NeedsLauncher() bool {
	return os.Getenv(baseEnv) == "" && Stable(buildinfo.Version) && len(keys()) > 0
}

func Launch(ctx context.Context, dir string, args []string) error {
	base, e := os.Executable()
	if e != nil {
		return e
	}
	dir, e = filepath.Abs(dir)
	if e != nil {
		return e
	}
	l := launcher{root: filepath.Join(dir, "updates"), dir: dir, base: base, agent: args[0] == "agent"}
	if !l.agent {
		l.database, e = config.LoadDatabase(os.LookupEnv)
		if e != nil {
			return e
		}
	}
	if e = mkdir(l.root); e != nil {
		return e
	}
	lock, e := os.Open(l.root)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return errors.New("Data directory is in use by another process")
	}
	j, e := load(l.root)
	if e != nil {
		return e
	}
	if j.Trial != "" {
		if e = l.rollback(ctx, j); e != nil {
			return holdRecovery(ctx, e)
		}
		j, e = load(l.root)
		if e != nil {
			return e
		}
	}
	if j.Active == "" || Newer(buildinfo.Version, j.Active) {
		j = journal{Previous: j.Active, Active: buildinfo.Version}
		if e = save(l.root, "state.json", j); e != nil {
			return e
		}
	}
	if e = prune(l.root, j.Active, j.Previous); e != nil {
		return e
	}
	for ctx.Err() == nil {
		version := j.Active
		if j.Trial != "" {
			version = j.Trial
		}
		bin, err := l.program(version)
		if err == nil {
			err = runChild(ctx, bin, args, j.Trial != "")
		}
		if ctx.Err() != nil {
			return nil
		}
		j, e = load(l.root)
		if e != nil {
			return e
		}
		if j.Trial != "" {
			fmt.Fprintln(os.Stderr, "update trial failed:", err)
			if e = l.rollback(ctx, j); e != nil {
				return holdRecovery(ctx, e)
			}
		} else {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != RestartCode {
				return err
			}
			p, _ := staged(filepath.Join(l.root, "staging"))
			if e = l.prepare(ctx, j, bin); e != nil {
				j.Task, j.Target = p.Task, p.Target
				fmt.Fprintln(os.Stderr, "update preparation failed:", e)
				j.Result, j.Reason = "failed", "Version switch preparation failed. Check backups, free space and service logs"
				if e = save(l.root, "state.json", j); e != nil {
					return e
				}
			}
		}
		j, e = load(l.root)
		if e != nil {
			return e
		}
	}
	return nil
}

func runChild(ctx context.Context, bin string, args []string, trial bool) error {
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), baseEnv+"="+buildinfo.Version, "NOTIFYRELAY_TRIAL=0")
	if trial {
		cmd.Env = append(cmd.Env, "NOTIFYRELAY_TRIAL=1")
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	childAttributes(cmd)
	if e := cmd.Start(); e != nil {
		return e
	}
	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Signal(syscall.SIGTERM) })
	defer stop()
	return cmd.Wait()
}
