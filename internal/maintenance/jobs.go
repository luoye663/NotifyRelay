package maintenance

import (
	"context"
	"crypto/rand"
	"errors"
	"time"
)

var (
	ErrBackupBusy        = errors.New("a backup is already running")
	ErrBackupUnavailable = errors.New("PostgreSQL backup tools are unavailable")
)

type BackupJob struct {
	ID     string  `json:"id"`
	Status string  `json:"status"`
	Backup *Backup `json:"backup,omitempty"`
}

func (s *Service) Driver() string        { return s.db.Options.Driver }
func (s *Service) BackupAvailable() bool { return s.backupAvailable }
func (s *Service) BackupJob() *BackupJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job.ID == "" {
		return nil
	}
	job := s.job
	return &job
}

// PostgreSQL 归档可能超过 HTTP 超时。整个主服务同时只允许一个后台备份，
// 关闭页面不取消任务，关机时停止客户端并在数据库关闭前记录结果。
func (s *Service) StartBackup(audit func(context.Context, BackupJob) error) (BackupJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job.Status == "running" {
		return BackupJob{}, ErrBackupBusy
	}
	if !s.backupAvailable || s.closed {
		return BackupJob{}, ErrBackupUnavailable
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	job := BackupJob{ID: rand.Text(), Status: "running"}
	s.job, s.jobCancel, s.jobDone = job, cancel, done
	go func(job BackupJob) {
		defer close(done)
		defer cancel()
		item, err := s.CreateBackup(ctx, "")
		if err == nil {
			job.Status, job.Backup = "succeeded", &item
		} else {
			job.Status = "failed"
			s.logger.Warn("backup failed", "component", "maintenance", "job_id", job.ID, "error", err)
		}
		auditCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := audit(auditCtx, job); err != nil {
			s.logger.Warn("backup audit failed", "component", "maintenance", "job_id", job.ID)
		}
		s.mu.Lock()
		s.job = job
		s.mu.Unlock()
	}(job)
	return job, nil
}
