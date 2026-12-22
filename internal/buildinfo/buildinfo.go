// Package buildinfo exposes metadata set by build-time linker flags.
package buildinfo

import (
	"runtime"

	"github.com/luoye663/NotifyRelay/internal/sqlitedriver"
)

var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

type Info struct {
	Version      string `json:"version"`
	Commit       string `json:"commit"`
	BuildTime    string `json:"build_time"`
	GoVersion    string `json:"go_version"`
	SQLite       string `json:"sqlite_version"`
	SQLiteDriver string `json:"sqlite_driver"`
}

func Current() Info {
	return Info{
		Version:      Version,
		Commit:       Commit,
		BuildTime:    BuildTime,
		GoVersion:    runtime.Version(),
		SQLite:       sqlitedriver.Version(),
		SQLiteDriver: sqlitedriver.Backend,
	}
}
