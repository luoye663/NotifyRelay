package update

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/operations"
)

type Progress struct {
	Task   string `json:"task_id,omitempty"`
	Target string `json:"target_version,omitempty"`
	Stage  string `json:"stage"`
	Bytes  int64  `json:"downloaded_bytes"`
	Total  int64  `json:"total_bytes"`
	Speed  int64  `json:"speed_bytes_per_second"`
	Error  string `json:"error,omitempty"`
}

type Status struct {
	Progress
	Timeline *Timeline `json:"timeline,omitempty"`

	Current    string `json:"current_version"`
	Base       string `json:"base_version"`
	Platform   string `json:"platform"`
	Disabled   string `json:"disabled,omitempty"`
	Latest     string `json:"latest_version,omitempty"`
	Notes      string `json:"notes,omitempty"`
	Published  string `json:"published_at,omitempty"`
	Size       int64  `json:"size,omitempty"`
	Checked    int64  `json:"checked_at,omitempty"`
	CheckError string `json:"check_error,omitempty"`
	Available  bool   `json:"available"`
	Checking   bool   `json:"checking"`
}

type Manager struct {
	mu           sync.Mutex
	dir          string
	status       Status
	etag         string
	cancel       context.CancelFunc
	restart      chan struct{}
	publish      func(Status)
	lastAttempt  time.Time
	failures     int
	postgresDisk *operations.DiskMonitor
}

func New(dir string) *Manager {
	s := Status{Progress: Progress{Stage: "idle"}, Current: buildinfo.Version, Base: os.Getenv(baseEnv), Platform: runtime.GOOS + "/" + runtime.GOARCH}
	root := filepath.Join(dir, "updates")
	switch {
	case !Stable(s.Current):
		s.Disabled = "Online installation is unavailable in development builds"
	case !Stable(s.Base) || len(keys()) == 0:
		s.Disabled = "Install an official release containing the update public key first"
	case runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64":
		s.Disabled = "Online installation is unavailable on this platform"
	case !executableVolume(root):
		s.Disabled = "Update directory is not writable or does not allow execution"
	default:
		j, err := load(root)
		if err != nil {
			s.Disabled = "Cannot read update state"
			break
		}
		if j.Result != "" {
			s.Progress = Progress{Task: j.Task, Target: j.Target, Stage: j.Result, Error: j.Reason}
		}
		if p, e := staged(filepath.Join(root, "staging")); e == nil && Newer(p.Target, s.Current) {
			s.Progress = p
			// 旧格式或轮换后已失去信任的暂存包不能继续显示为“校验通过”。
			if _, err := verified(filepath.Join(root, "staging"), p.Target); err != nil {
				s.Stage, s.Error = "failed", "Staged update verification failed. Download again"
				_ = os.RemoveAll(filepath.Join(root, "staging"))
			} else if j.Result == "failed" && j.Task == p.Task {
				s.Error = j.Reason
			}
		} else {
			_ = os.RemoveAll(filepath.Join(root, "staging"))
		}
	}
	if s.Base == "" {
		s.Base = s.Current
	}
	m := &Manager{dir: root, status: s, restart: make(chan struct{})}
	if s.Disabled == "" {
		m.restoreTimeline()
	}
	return m
}

// ConfigurePostgres 使用本地备份卷和远端应用数据量预估升级空间。
func (m *Manager) ConfigurePostgres(disk *operations.DiskMonitor, available bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.postgresDisk = disk
	if !available && m.status.Disabled == "" {
		m.status.Disabled = "Install matching PostgreSQL client tools to enable backups"
	}
}

func staged(dir string) (Progress, error) {
	var p Progress
	raw, e := os.ReadFile(filepath.Join(dir, "ready.json"))
	if e != nil || json.Unmarshal(raw, &p) != nil || p.Stage != "ready" || !Stable(p.Target) || p.Task == "" {
		return p, errors.New("No update available")
	}
	return p, nil
}

func (m *Manager) Status() Status { m.mu.Lock(); defer m.mu.Unlock(); return m.status }

func (m *Manager) OnProgress(f func(Status)) { m.mu.Lock(); defer m.mu.Unlock(); m.publish = f }

func (m *Manager) changed() {
	m.recordStep()
	if m.publish != nil {
		m.publish(m.status)
	}
}

func (m *Manager) Restarting() <-chan struct{} { return m.restart }

func (m *Manager) Check(ctx context.Context, proxy string, manual bool, interval time.Duration) error {
	m.mu.Lock()
	wait := interval
	if manual {
		wait = 30 * time.Second
	} else if m.failures > 0 {
		wait = min(wait, time.Minute<<min(m.failures, 6))
	}
	if m.status.Checking || time.Since(m.lastAttempt) < wait || !Stable(m.status.Current) {
		m.mu.Unlock()
		return nil
	}
	etag := m.etag
	m.status.Checking = true
	m.lastAttempt = time.Now()
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	rel, tag, e := latest(ctx, proxy, etag)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.Checking = false
	defer func() {
		if m.publish != nil {
			m.publish(Status{Progress: Progress{Stage: "checked"}})
		}
	}()
	if e != nil {
		m.failures++
		m.status.CheckError = e.Error()
		return e
	}
	m.failures = 0
	m.status.Checked = time.Now().UnixMilli()
	m.status.CheckError = ""
	if rel != nil {
		m.status.Latest, m.status.Notes, m.status.Published, m.status.Size = rel.Tag, rel.Body, rel.Published, 0
		m.status.Available = Newer(rel.Tag, m.status.Current)
		for _, a := range rel.Assets {
			if a.Name == Archive(runtime.GOARCH) {
				m.status.Size = a.Size
			}
		}
		m.etag = tag
	}
	return nil
}

type release struct {
	Tag        string `json:"tag_name"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Published  string `json:"published_at"`
	Assets     []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

func latest(ctx context.Context, proxy, etag string) (*release, string, error) {
	c, e := client(proxy)
	if e != nil {
		return nil, "", e
	}
	defer c.CloseIdleConnections()
	return checkLatest(ctx, c, etag)
}

func checkLatest(ctx context.Context, c *http.Client, etag string) (*release, string, error) {
	r, e := get(ctx, c, apiURL, etag)
	if e != nil {
		return nil, "", e
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusNotModified {
		return nil, etag, nil
	}
	b, e := readSmall(r.Body, 1<<20)
	var v release
	if e != nil || json.Unmarshal(b, &v) != nil || v.Draft || v.Prerelease || !Stable(v.Tag) {
		return nil, "", errors.New("Cannot parse GitHub release")
	}
	if _, err := time.Parse(time.RFC3339, v.Published); err != nil {
		v.Published = ""
	}
	return &v, r.Header.Get("ETag"), nil
}

func (m *Manager) Action(action, target, task, proxy string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := &m.status
	if s.Disabled != "" {
		return errors.New(s.Disabled)
	}
	if s.Stage == "restarting" {
		return errors.New("Restarting")
	}
	dir := filepath.Join(m.dir, "staging")
	switch action {
	case "cancel":
		if task == "" || task != s.Task || target != s.Target {
			return errors.New("Update task changed")
		}
		if m.cancel != nil {
			m.cancel()
			return nil
		}
		if e := os.RemoveAll(dir); e != nil {
			return e
		}
		s.Progress = Progress{Stage: "idle"}
	case "download":
		if !Newer(target, s.Current) {
			return errors.New("Invalid target version")
		}
		if m.cancel != nil || s.Stage == "ready" {
			if s.Target == target {
				return nil
			}
			return errors.New("Cancel the previous update first")
		}
		if task == "" {
			task = rand.Text()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		m.cancel = cancel
		s.Progress = Progress{Stage: "verifying", Target: target, Task: task}
		go m.download(ctx, dir, target, proxy)
	case "restart":
		if s.Stage != "ready" || s.Task != task || s.Target != target || !Newer(target, s.Current) {
			return errors.New("Confirm the version to install again")
		}
		if _, e := verified(dir, target); e != nil {
			s.Stage, s.Error = "failed", e.Error()
			m.changed()
			return e
		}
		s.Stage, s.Error = "restarting", ""
		// 先持久化最后一个步骤，再通知服务退出。
		m.changed()
		close(m.restart)
		return nil
	default:
		return errors.New("Unsupported update action")
	}
	m.changed()
	return nil
}

func (m *Manager) progress(stage string, n, total, speed int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.Stage, m.status.Bytes, m.status.Total, m.status.Speed = stage, n, total, speed
	m.changed()
}

func (m *Manager) download(ctx context.Context, dir, target, proxy string) {
	e := m.prepare(ctx, dir, target, proxy)
	m.finishDownload(ctx, dir, e)
}

func (m *Manager) finishDownload(ctx context.Context, dir string, e error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.cancel()
	m.cancel = nil
	p := m.status.Progress
	p.Stage, p.Speed = "ready", 0
	if e == nil && ctx.Err() == nil {
		e = save(dir, "ready.json", p)
	}
	if e != nil || ctx.Err() != nil {
		_ = os.RemoveAll(dir)
		switch ctx.Err() {
		case context.Canceled:
			p = Progress{Stage: "idle"}
		case context.DeadlineExceeded:
			p.Stage, p.Error = "failed", "Download timed out"
		default:
			p.Stage, p.Error = "failed", e.Error()
		}
	}
	m.status.Progress = p
	m.changed()
}

func (m *Manager) prepare(ctx context.Context, dir, target, proxy string) error {
	c, e := client(proxy)
	if e != nil {
		return e
	}
	defer c.CloseIdleConnections()
	return m.prepareWithClient(ctx, dir, target, c)
}

func (m *Manager) prepareWithClient(ctx context.Context, dir, target string, c *http.Client) error {
	base := "https://github.com/" + Repo + "/releases/download/" + target + "/"
	body, e := fetch(ctx, c, base, "update.json")
	if e != nil {
		return e
	}
	sig, e := fetch(ctx, c, base, "update.json.sig")
	if e != nil {
		return e
	}
	a, e := Verify(body, sig, target)
	if e != nil {
		return e
	}
	if e = os.RemoveAll(dir); e != nil {
		return e
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		return e
	}
	// 独立 Agent 没有主库，必须用真实存在的更新目录探测卷空间。
	var disk operations.DiskSnapshot
	if m.postgresDisk != nil {
		disk = m.postgresDisk.Refresh(ctx)
	} else {
		probePath := filepath.Join(filepath.Dir(m.dir), "notifyrelay.db")
		if _, err := os.Stat(probePath); errors.Is(err, os.ErrNotExist) {
			probePath = m.dir
		}
		disk = (operations.OSProbe{}).Probe(ctx, probePath)
	}
	if disk.Err != nil || disk.FreeBytes < uint64(a.Size+maxBinary+2*(disk.DatabaseBytes+disk.WALBytes)) {
		return errors.New("Insufficient space for extraction and backup")
	}
	for name, b := range map[string][]byte{"update.json": body, "update.json.sig": sig} {
		f, e := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		_, e = f.Write(b)
		if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
			return e
		}
	}
	m.progress("downloading", 0, a.Size, 0)
	r, e := get(ctx, c, base+a.Filename, "")
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.ContentLength >= 0 && r.ContentLength != a.Size {
		return errors.New("File size differs from signed manifest")
	}
	f, e := os.CreateTemp(dir, "archive-")
	if e != nil {
		return e
	}
	defer f.Close()
	defer os.Remove(f.Name())
	h := sha256.New()
	w := io.MultiWriter(f, h)
	start := time.Now()
	last := start
	var n int64
	buf := make([]byte, 64<<10)
	for n < a.Size {
		count, err := r.Body.Read(buf)
		if count > 0 {
			if _, e = w.Write(buf[:count]); e != nil {
				return e
			}
			n += int64(count)
			if time.Since(last) >= 500*time.Millisecond {
				last = time.Now()
				m.progress("downloading", n, a.Size, int64(float64(n)/time.Since(start).Seconds()))
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return errors.New("Package download interrupted")
		}
	}
	m.progress("checksum", n, a.Size, 0)
	if _, end := r.Body.Read(buf[:1]); n != a.Size || end != io.EOF || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return errors.New("Package SHA-256 verification failed")
	}
	m.progress("extracting", n, a.Size, 0)
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return e
	}
	if e = unpack(f, dir, a); e != nil {
		return e
	}
	bin, e := verified(dir, target)
	if e != nil {
		return e
	}
	m.progress("version_check", n, a.Size, 0)
	return checkVersion(ctx, bin, target)
}

func checkVersion(ctx context.Context, bin, target string) error {
	check, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	cmd := exec.CommandContext(check, bin, "version")
	cmd.Env = []string{}
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		switch {
		case errors.Is(check.Err(), context.DeadlineExceeded):
			return errors.New("Version self-check timed out")
		case errors.Is(err, os.ErrPermission):
			return errors.New("Cannot execute the update. Check directory permissions and mount options")
		case errors.Is(err, syscall.ENOEXEC):
			return fmt.Errorf("Wrong executable format or architecture for %s/%s", runtime.GOOS, runtime.GOARCH)
		case errors.As(err, &exit):
			// 通过签名和摘要校验的同架构程序仍可能依赖主机不支持的 CPU 指令。
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signal() == syscall.SIGILL {
				return errors.New("Unsupported CPU instruction (SIGILL). Use a compatible package or image")
			}
			return fmt.Errorf("Update self-check exited unexpectedly (%s)", exit.ProcessState)
		default:
			return fmt.Errorf("Cannot start update: %w", err)
		}
	}
	line, _, ok := strings.Cut(string(out), "\n")
	if !ok || line != "notifyd "+target {
		if actual, found := strings.CutPrefix(line, "notifyd "); found && Stable(actual) && actual != target {
			return fmt.Errorf("Update version mismatch. Expected %s, got %s", target, actual)
		}
		return fmt.Errorf("Invalid version output. Expected notifyd %s", target)
	}
	return nil
}

func InTrial() bool { return os.Getenv("NOTIFYRELAY_TRIAL") == "1" }

func (m *Manager) Committed() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.Stage, m.status.Target, m.status.Error = "success", m.status.Current, ""
	m.changed()
}
