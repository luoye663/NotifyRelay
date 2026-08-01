// Package operations contains shared, inexpensive operational state.
package operations

import (
	"context"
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
	var stat syscall.Statfs_t
	if err := syscall.Statfs(databasePath, &stat); err != nil {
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

func DiskCritical(snapshot DiskSnapshot, minBytes uint64, minPercent float64) bool {
	if snapshot.Err != nil || snapshot.TotalBytes == 0 {
		return snapshot.Err != nil
	}
	return snapshot.FreeBytes < minBytes || snapshot.FreePercent() < minPercent
}
