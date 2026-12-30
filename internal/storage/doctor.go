package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/luoye663/NotifyRelay/internal/config"
)

type DoctorReport struct {
	DataDir       string
	Permissions   os.FileMode
	FreeDiskBytes uint64
	Checks        Checks
}

func Doctor(ctx context.Context, dataDir string, full bool) (DoctorReport, error) {
	return DoctorWith(ctx, dataDir, full, config.Database{Driver: config.SQLite})
}

func DoctorWith(ctx context.Context, dataDir string, full bool, opts config.Database) (DoctorReport, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return DoctorReport{}, fmt.Errorf("create data directory: %w", err)
	}
	absolute, err := filepath.Abs(dataDir)
	if err != nil {
		return DoctorReport{}, fmt.Errorf("resolve data directory: %w", err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return DoctorReport{}, fmt.Errorf("stat data directory: %w", err)
	}
	if !info.IsDir() {
		return DoctorReport{}, fmt.Errorf("data directory is not a directory")
	}
	probe, err := os.CreateTemp(absolute, ".notifyrelay-write-check-*")
	if err != nil {
		return DoctorReport{}, fmt.Errorf("data directory is not writable: %w", err)
	}
	probeName := probe.Name()
	if err := probe.Close(); err != nil {
		_ = os.Remove(probeName)
		return DoctorReport{}, fmt.Errorf("close permission probe: %w", err)
	}
	if err := os.Remove(probeName); err != nil {
		return DoctorReport{}, fmt.Errorf("remove permission probe: %w", err)
	}
	var filesystem syscall.Statfs_t
	if err := syscall.Statfs(absolute, &filesystem); err != nil {
		return DoctorReport{}, fmt.Errorf("inspect disk space: %w", err)
	}
	var database *Database
	if opts.Driver == config.Postgres {
		database, err = ConnectWith(ctx, absolute, opts)
	} else {
		database, err = OpenWith(ctx, absolute, opts)
	}
	if err != nil {
		return DoctorReport{}, err
	}
	defer database.Close()
	checks, err := database.Check(ctx, full)
	if err != nil {
		return DoctorReport{}, err
	}
	return DoctorReport{
		DataDir: absolute, Permissions: info.Mode().Perm(),
		FreeDiskBytes: filesystem.Bavail * uint64(filesystem.Bsize), Checks: checks,
	}, nil
}
