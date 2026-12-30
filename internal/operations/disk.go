// Package operations contains shared, inexpensive operational state.
package operations

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"syscall"
	"time"
)

type DiskSnapshot struct {
	DatabaseBytes int64
	WALBytes      int64
	FreeBytes     uint64
	TotalBytes    uint64
	At            time.Time
	Err           error
}

func (s DiskSnapshot) FreePercent() float64 {
	if s.TotalBytes == 0 {
		return 0
	}
	return float64(s.FreeBytes) * 100 / float64(s.TotalBytes)
}

type DiskProbe interface {
	Probe(context.Context, string) DiskSnapshot
}

type OSProbe struct{}

func (OSProbe) Probe(_ context.Context, databasePath string) DiskSnapshot {
	result := DiskSnapshot{At: time.Now()}
	if info, err := os.Stat(databasePath); err == nil {
		result.DatabaseBytes = info.Size()
	} else if !os.IsNotExist(err) {
		result.Err = err
	}
	if info, err := os.Stat(databasePath + "-wal"); err == nil {
		result.WALBytes = info.Size()
	} else if !os.IsNotExist(err) && result.Err == nil {
		result.Err = err
	}
	return localDisk(databasePath, result)
}

// PostgreSQL 只统计本应用的表、索引和 TOAST，空闲空间指向保存密钥、备份和升级包的本地目录。
type PostgresProbe struct{ DB *sql.DB }

func (p PostgresProbe) Probe(ctx context.Context, dir string) DiskSnapshot {
	result := DiskSnapshot{At: time.Now()}
	result.Err = p.DB.QueryRowContext(ctx, `SELECT coalesce(sum(pg_total_relation_size(oid)),0)::bigint FROM pg_class WHERE relnamespace='notifyrelay'::regnamespace AND relkind IN ('r','m')`).Scan(&result.DatabaseBytes)
	return localDisk(dir, result)
}

func localDisk(path string, result DiskSnapshot) DiskSnapshot {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		if result.Err == nil {
			result.Err = err
		}
	} else {
		result.FreeBytes = stat.Bavail * uint64(stat.Bsize)
		result.TotalBytes = stat.Blocks * uint64(stat.Bsize)
	}
	return result
}

type DiskMonitor struct {
	mu       sync.RWMutex
	probe    DiskProbe
	path     string
	snapshot DiskSnapshot
}

func NewDiskMonitor(path string, probe DiskProbe) *DiskMonitor {
	if probe == nil {
		probe = OSProbe{}
	}
	return &DiskMonitor{path: path, probe: probe}
}

func (m *DiskMonitor) Refresh(ctx context.Context) DiskSnapshot {
	value := m.probe.Probe(ctx, m.path)
	m.mu.Lock()
	m.snapshot = value
	m.mu.Unlock()
	return value
}

func (m *DiskMonitor) Snapshot() DiskSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshot
}

type StorageProtection struct {
	Critical bool
	Reason   string
}

func EvaluateStorage(snapshot DiskSnapshot, maxDatabaseBytes int64, minFreeBytes uint64, minFreePercent float64) StorageProtection {
	if snapshot.Err != nil {
		return StorageProtection{Critical: true, Reason: "probe_error"}
	}
	if maxDatabaseBytes > 0 && snapshot.DatabaseBytes+snapshot.WALBytes >= maxDatabaseBytes {
		return StorageProtection{Critical: true, Reason: "database_size"}
	}
	if snapshot.TotalBytes > 0 && snapshot.FreeBytes < minFreeBytes {
		return StorageProtection{Critical: true, Reason: "free_bytes"}
	}
	if snapshot.TotalBytes > 0 && snapshot.FreePercent() < minFreePercent {
		return StorageProtection{Critical: true, Reason: "free_percent"}
	}
	return StorageProtection{}
}
