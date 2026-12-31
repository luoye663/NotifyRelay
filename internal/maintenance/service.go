// Package maintenance implements retention, database upkeep, and online backups.
package maintenance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/events"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

type Backup struct {
	Name      string    `json:"name"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

type Checkpoint struct {
	Busy, LogFrames, Checkpointed int
	Duration                      time.Duration
}

type Service struct {
	db              *storage.Database
	ingestDepth     func() int
	dataDir         string
	clock           clock.Clock
	settings        func(context.Context) (management.Settings, error)
	monitor         *operations.DiskMonitor
	metrics         *observability.Metrics
	events          *events.Bus
	logger          *slog.Logger
	backupMu        sync.Mutex
	backupAvailable bool
	job             BackupJob
	jobCancel       context.CancelFunc
	jobDone         chan struct{}
	closed          bool
	stop            chan struct{}
	done            chan struct{}
	mu              sync.Mutex
	running         bool
	lastWarn        time.Time
}

func New(db *storage.Database, dataDir string, timeSource clock.Clock, settings func(context.Context) (management.Settings, error), monitor *operations.DiskMonitor, metrics *observability.Metrics, bus *events.Bus, logger *slog.Logger) *Service {
	available := true
	if db.Postgres() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := postgres.Prerequisites(ctx, db.Read); err != nil {
			available = false
			logger.Warn("PostgreSQL backup and online installation unavailable", "component", "maintenance", "error", err)
		}
	}
	return &Service{db: db, backupAvailable: available, dataDir: dataDir, clock: timeSource, settings: settings, monitor: monitor, metrics: metrics, events: bus, logger: logger}
}

func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.closed = false
	s.running, s.stop, s.done = true, make(chan struct{}), make(chan struct{})
	stop, done := s.stop, s.done
	s.mu.Unlock()
	go s.loop(ctx, stop, done)
}

func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	if s.running {
		close(s.stop)
		s.running = false
	}
	if s.jobCancel != nil {
		s.jobCancel()
	}
	done, jobDone := s.done, s.jobDone
	s.mu.Unlock()
	for _, ch := range []chan struct{}{done, jobDone} {
		if ch == nil {
			continue
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (s *Service) loop(ctx context.Context, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	// 大批历史清理独立执行，避免拖延磁盘保护、队列指标和 WAL 检查点。
	cleanupCtx, cancel := context.WithCancel(ctx)
	var cleanup sync.WaitGroup
	cleanup.Go(func() { s.retentionLoop(cleanupCtx) })
	defer func() { cancel(); cleanup.Wait() }()
	diskTicker := time.NewTicker(30 * time.Second)
	checkpointTicker := time.NewTicker(5 * time.Minute)
	optimizeTicker := time.NewTicker(24 * time.Hour)
	defer diskTicker.Stop()
	defer checkpointTicker.Stop()
	defer optimizeTicker.Stop()
	s.RefreshDisk(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-stop:
			return
		case <-diskTicker.C:
			s.RefreshDisk(ctx)
		case <-checkpointTicker.C:
			if s.db.Postgres() {
				continue
			}
			if _, err := s.Checkpoint(ctx); err != nil && ctx.Err() == nil {
				s.logger.Warn("WAL checkpoint failed", "component", "maintenance", "error_code", "CHECKPOINT_FAILED")
			}
		case <-optimizeTicker.C:
			if s.db.Postgres() {
				continue
			}
			started := time.Now()
			_, err := s.db.Write.ExecContext(ctx, "PRAGMA optimize")
			s.logger.Info("SQLite optimize completed", "component", "maintenance", "duration_ms", time.Since(started).Milliseconds(), "success", err == nil)
		}
	}
}

func (s *Service) RefreshDisk(ctx context.Context) operations.DiskSnapshot {
	value := s.monitor.Refresh(ctx)
	if s.metrics != nil {
		s.metrics.DBBytes.Set(float64(value.DatabaseBytes))
		s.metrics.WALBytes.Set(float64(value.WALBytes))
		s.metrics.DiskFree.Set(float64(value.FreeBytes))
		s.metrics.QueuePending.Reset()
		s.metrics.QueueOldest.Reset()
		s.metrics.ChannelBlocked.Reset()
		rows, err := s.db.Read.QueryContext(ctx, `SELECT c.id,count(d.id),min(d.created_at_ms),c.blocked_until_ms FROM channels c LEFT JOIN deliveries d ON d.channel_id=c.id AND d.status IN ('pending','retry','processing') WHERE c.archived_at_ms IS NULL GROUP BY c.id`)
		if err == nil {
			now := s.clock.Now()
			seen := false
			for rows.Next() {
				seen = true
				var id string
				var count int
				var oldest, blocked sql.NullInt64
				if rows.Scan(&id, &count, &oldest, &blocked) == nil {
					s.metrics.QueuePending.WithLabelValues(id).Set(float64(count))
					if oldest.Valid {
						s.metrics.QueueOldest.WithLabelValues(id).Set(max(0, now.Sub(time.UnixMilli(oldest.Int64)).Seconds()))
					}
					if blocked.Valid && blocked.Int64 > now.UnixMilli() {
						s.metrics.ChannelBlocked.WithLabelValues(id).Set(1)
					} else {
						s.metrics.ChannelBlocked.WithLabelValues(id).Set(0)
					}
				}
			}
			rows.Close()
			if !seen {
				s.metrics.QueuePending.WithLabelValues("none").Set(0)
				s.metrics.QueueOldest.WithLabelValues("none").Set(0)
				s.metrics.ChannelBlocked.WithLabelValues("none").Set(0)
			}
		}
		var open int
		if s.db.Read.QueryRowContext(ctx, `SELECT count(*) FROM digest_buckets WHERE status='open'`).Scan(&open) == nil {
			s.metrics.DigestOpen.Set(float64(open))
		}
	}
	settings, err := s.settings(ctx)
	protection := operations.StorageProtection{}
	if err == nil {
		protection = operations.EvaluateStorage(value, settings.MaxDatabaseBytes, settings.MinFreeDiskBytes, settings.MinFreeDiskPercent)
	}
	if protection.Critical {
		now := s.clock.Now()
		s.mu.Lock()
		publish := s.lastWarn.IsZero() || now.Sub(s.lastWarn) >= time.Minute
		if publish {
			s.lastWarn = now
		}
		s.mu.Unlock()
		if publish {
			s.logger.Warn("critical storage protection active", "component", "storage", "error_code", "STORAGE_CRITICAL", "reason", protection.Reason, "database_bytes", value.DatabaseBytes, "wal_bytes", value.WALBytes, "free_bytes", value.FreeBytes, "free_percent", value.FreePercent())
			if s.events != nil {
				s.events.Publish(events.Event{Type: "system.warning", At: now, Data: map[string]any{"code": "STORAGE_CRITICAL", "reason": protection.Reason, "database_bytes": value.DatabaseBytes, "wal_bytes": value.WALBytes, "free_bytes": value.FreeBytes}})
			}
		}
	}
	return value
}

func (s *Service) Checkpoint(ctx context.Context) (Checkpoint, error) {
	started := time.Now()
	result := Checkpoint{}
	if s.db.Postgres() {
		return result, errors.New("WAL checkpoints are managed by PostgreSQL")
	}
	err := s.db.Write.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&result.Busy, &result.LogFrames, &result.Checkpointed)
	result.Duration = time.Since(started)
	s.logger.Info("WAL checkpoint completed", "component", "maintenance", "duration_ms", result.Duration.Milliseconds(), "busy", result.Busy, "log_frames", result.LogFrames, "checkpointed_frames", result.Checkpointed, "success", err == nil)
	return result, err
}

func (s *Service) IntegrityCheck(ctx context.Context) (string, error) {
	if s.db.Postgres() {
		c, err := s.db.Check(ctx, true)
		return c.Integrity, err
	}
	var result string
	// Serialize this expensive administrator operation with SQLite writes and
	// checkpoints. Running it on a pooled reader can return SQLITE_LOCKED when
	// another connection changes the WAL state.
	err := s.db.Write.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result)
	if err == nil && result != "ok" {
		err = fmt.Errorf("integrity_check returned %q", result)
	}
	return result, err
}

func (s *Service) Running() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.running }
func (s *Service) Stopped() bool {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

var backupName = regexp.MustCompile(`^notifyrelay-[0-9]{8}T[0-9]{6}(?:-[0-9]+)?\.(?:db|dump)$`)

func (s *Service) CreateBackup(ctx context.Context, output string) (Backup, error) {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	if err := s.secureBackupDirectory(); err != nil {
		return Backup{}, err
	}
	path, err := s.safeOutput(output)
	if err != nil {
		return Backup{}, err
	}
	if err := CreateFile(ctx, s.db, path); err != nil {
		return Backup{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return Backup{}, err
	}
	return Backup{Name: filepath.Base(path), SizeBytes: info.Size(), CreatedAt: info.ModTime().UTC()}, nil
}

func CreateFile(ctx context.Context, db *storage.Database, output string) error {
	path, err := filepath.Abs(strings.TrimSpace(output))
	if err != nil || filepath.Ext(path) != backupExt(db) {
		return fmt.Errorf("backup output must be a %s file", backupExt(db))
	}
	parent := filepath.Dir(path)
	if info, err := os.Lstat(parent); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("backup parent must not be a symlink")
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return errors.New("backup path must not traverse symlinks")
	}
	if db.Postgres() {
		if err := db.MigrationsCurrent(ctx); err != nil {
			return err
		}
		return postgres.CreateArchive(ctx, db.Options, path)
	}
	return createFile(ctx, db, path)
}

func createFile(ctx context.Context, db *storage.Database, path string) error {
	// 排他创建空文件，确保复制期间备份也只有当前用户可读写。
	output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if os.IsExist(err) {
		return errors.New("backup output already exists")
	}
	if err != nil {
		return err
	}
	failed := true
	defer func() {
		if failed {
			_ = os.Remove(path)
		}
	}()
	if err := output.Close(); err != nil {
		return err
	}
	// 独立连接只读已提交的快照，不占用接入和投递共用的唯一写连接。
	source, err := sql.Open("sqlite", storage.BackupSourceDSN(db.Path))
	if err != nil {
		return err
	}
	// VACUUM INTO 为源和目标分别分配页缓存。只在复制连接上将每份缓存
	// 限到约 2 MiB，避免在小内存容器里挤占业务写入和 WAL 所需的文件缓存。
	_, err = source.ExecContext(ctx, "PRAGMA cache_size=-2048; VACUUM INTO ?", path)
	if err = errors.Join(err, source.Close()); err != nil {
		return fmt.Errorf("online backup: %w", err)
	}
	if err := setPrivateFileMode(path); err != nil {
		return fmt.Errorf("secure backup permissions: %w", err)
	}
	if err := Verify(ctx, path); err != nil {
		return err
	}
	failed = false
	return nil
}

func setPrivateFileMode(path string) error {
	pathInfo, err := os.Lstat(path)
	if err != nil || !pathInfo.Mode().IsRegular() || pathInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("backup output is not a regular file")
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	openedInfo, err := file.Stat()
	if err != nil || !os.SameFile(pathInfo, openedInfo) {
		return errors.New("backup output changed during creation")
	}
	if err := file.Chmod(0o600); err != nil {
		return err
	}
	currentInfo, err := os.Lstat(path)
	if err != nil || currentInfo.Mode()&os.ModeSymlink != 0 || !os.SameFile(openedInfo, currentInfo) {
		return errors.New("backup output changed while securing permissions")
	}
	if currentInfo.Mode().Perm() != 0o600 {
		return fmt.Errorf("backup mode is %04o, want 0600", currentInfo.Mode().Perm())
	}
	return nil
}

func (s *Service) secureBackupDirectory() error {
	directory, err := filepath.Abs(filepath.Join(s.dataDir, "backups"))
	if err != nil {
		return err
	}
	info, err := os.Lstat(directory)
	if os.IsNotExist(err) {
		if err := os.Mkdir(directory, 0o700); err != nil && !os.IsExist(err) {
			return err
		}
		info, err = os.Lstat(directory)
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("backup directory must be a real directory")
	}
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer dir.Close()
	openedInfo, err := dir.Stat()
	currentInfo, currentErr := os.Lstat(directory)
	if err != nil || currentErr != nil || currentInfo.Mode()&os.ModeSymlink != 0 || !os.SameFile(openedInfo, currentInfo) {
		return errors.New("backup directory changed while securing permissions")
	}
	if err := dir.Chmod(0o700); err != nil {
		return err
	}
	secured, err := dir.Stat()
	if err != nil || secured.Mode().Perm() != 0o700 {
		return errors.New("backup directory permissions could not be secured")
	}
	return nil
}

func backupExt(db *storage.Database) string {
	if db.Postgres() {
		return ".dump"
	}
	return ".db"
}

func (s *Service) safeOutput(output string) (string, error) {
	backupDir, err := filepath.Abs(filepath.Join(s.dataDir, "backups"))
	if err != nil {
		return "", err
	}
	if output == "" {
		stem := "notifyrelay-" + s.clock.Now().UTC().Format("20060102T150405")
		output = filepath.Join(backupDir, stem+backupExt(s.db))
		for suffix := 1; ; suffix++ {
			if _, statErr := os.Lstat(output); os.IsNotExist(statErr) {
				if !s.db.Postgres() {
					break
				}
				if _, e := os.Lstat(output + ".json"); os.IsNotExist(e) {
					break
				} else if e != nil {
					return "", e
				}
			} else if statErr != nil {
				return "", statErr
			}
			output = filepath.Join(backupDir, fmt.Sprintf("%s-%d%s", stem, suffix, backupExt(s.db)))
		}
	}
	path, err := filepath.Abs(output)
	if err != nil {
		return "", err
	}
	if filepath.Dir(path) != backupDir || !backupName.MatchString(filepath.Base(path)) {
		return "", errors.New("backup path must use an application backup name inside data/backups")
	}
	if info, err := os.Lstat(backupDir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("backup directory must not be a symlink")
	}
	return path, nil
}

func (s *Service) ListBackups() ([]Backup, error) {
	directory := filepath.Join(s.dataDir, "backups")
	if err := s.secureBackupDirectory(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	result := []Backup{}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || !backupName.MatchString(entry.Name()) {
			continue
		}
		info, err := os.Lstat(filepath.Join(directory, entry.Name()))
		if err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
			result = append(result, Backup{Name: entry.Name(), SizeBytes: info.Size(), CreatedAt: info.ModTime().UTC()})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].CreatedAt.After(result[j].CreatedAt) })
	return result, nil
}

func Verify(ctx context.Context, path string) error {
	abs, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil || abs == "" {
		return errors.New("invalid backup path")
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("backup must be a regular file")
	}
	if filepath.Ext(abs) == ".dump" {
		return postgres.Verify(ctx, abs)
	}
	db, err := sql.Open("sqlite", storage.VerifyDSN(abs))
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		if err != nil {
			return err
		}
		return fmt.Errorf("integrity_check returned %q", integrity)
	}
	status, err := storage.Status(ctx, db)
	if err != nil {
		return err
	}
	for _, item := range status {
		if !item.Applied {
			return fmt.Errorf("backup migration %04d is pending", item.Version)
		}
	}
	return nil
}
