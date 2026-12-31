package postgres

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luoye663/NotifyRelay/internal/config"
)

const (
	BackupTimeout  = 30 * time.Minute
	RestoreTimeout = 60 * time.Minute
)

func tool(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	// 不向外部程序传递主密钥、数据库 URL、代理凭据或环境中的 PGOPTIONS。
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C", "LC_ALL=C", "HOME=" + os.Getenv("HOME")}
	return cmd
}

// pg_restore 新版本可能输出旧服务端不支持的 SET 语句，先确认备份和还原工具都与服务端同主版本。
func CheckTools(ctx context.Context, major int) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, name := range []string{"pg_dump", "pg_restore"} {
		out, err := tool(ctx, name, "--version").Output()
		var version int
		if err != nil {
			return fmt.Errorf("PostgreSQL %d client required: cannot run %s", major, name)
		}
		if _, err = fmt.Sscanf(string(out), name+" (PostgreSQL) %d", &version); err != nil || version != major {
			return fmt.Errorf("%s must match PostgreSQL server major version %d", name, major)
		}
	}
	return nil
}

func runTool(ctx context.Context, opts config.Database, dir string, in, out *os.File, name string, args ...string) error {
	cfg, err := pgx.ParseConfig(opts.AdminURL())
	if err != nil || len(cfg.Fallbacks) > 0 {
		return errors.New("invalid PostgreSQL maintenance connection")
	}
	u, err := url.Parse(opts.AdminURL())
	if err != nil {
		return errors.New("invalid PostgreSQL maintenance URL")
	}
	cmd := tool(ctx, name, append([]string{"--no-password"}, args...)...)
	if in != nil {
		cmd.Stdin = in
	}
	if out != nil {
		cmd.Stdout = out
	}
	q := u.Query()
	cmd.Env = append(cmd.Env, "PGHOST="+cfg.Host, "PGPORT="+strconv.Itoa(int(cfg.Port)), "PGDATABASE="+cfg.Database,
		"PGUSER="+cfg.User, "PGAPPNAME=notifyrelay_maintenance", "PGCONNECT_TIMEOUT="+strconv.Itoa(max(5, int(cfg.ConnectTimeout.Seconds()))))
	for _, param := range []string{"sslmode", "sslrootcert", "sslcert", "sslkey"} {
		if value := q.Get(param); value != "" {
			cmd.Env = append(cmd.Env, "PG"+strings.ToUpper(param)+"="+value)
		}
	}
	if cfg.Password != "" {
		if strings.ContainsAny(cfg.Password, "\r\n") {
			return errors.New("PostgreSQL password contains a line break")
		}
		// libpq 读取 0600 的口令文件。Linux 上仅传入已解除目录链接的描述符，
		// 即使进程中断也不会留下明文密码，命令行和进程环境均不包含口令。
		pass, err := os.CreateTemp(dir, ".pgpass-")
		if err != nil {
			return err
		}
		defer pass.Close()
		path := pass.Name()
		if runtime.GOOS == "linux" {
			if err := os.Remove(path); err != nil {
				return err
			}
			cmd.ExtraFiles = []*os.File{pass}
			path = "/proc/self/fd/3"
		} else {
			defer os.Remove(path)
		}
		escaped := strings.NewReplacer(`\`, `\\`, ":", `\:`).Replace(cfg.Password)
		if _, err = pass.WriteString("*:*:*:*:" + escaped + "\n"); err != nil {
			return err
		}
		if _, err = pass.Seek(0, io.SeekStart); err != nil {
			return err
		}
		cmd.Env = append(cmd.Env, "PGPASSFILE="+path)
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// 工具的 stderr 可能带有服务端返回的业务内容，不回传到 API、控制台或日志。
		return fmt.Errorf("%s failed, check client version, connection, permissions and available space", name)
	}
	return nil
}

func dump(ctx context.Context, opts config.Database, dir, snapshot string, f *os.File) error {
	return runTool(ctx, opts, dir, nil, f, "pg_dump", "--format=custom", "--no-owner", "--no-privileges",
		"--schema="+Schema, "--snapshot="+snapshot, "--lock-wait-timeout=15s")
}

func restore(ctx context.Context, opts config.Database, dir string, f *os.File) error {
	// 只向已经隔离的空命名空间恢复。真实库名通过 PGDATABASE 传递，不让其被二次解析成连接串。
	return runTool(ctx, opts, dir, f, nil, "pg_restore", "--single-transaction", "--exit-on-error", "--no-owner", "--no-privileges",
		"--dbname=application_name=notifyrelay_restore")
}
