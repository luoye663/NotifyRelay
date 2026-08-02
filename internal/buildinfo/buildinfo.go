// Package buildinfo exposes metadata set by build-time linker flags.
package buildinfo

import (
	"runtime"

	sqlite3 "modernc.org/sqlite/lib"
)

var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time"`
	GoVersion string `json:"go_version"`
	SQLite    string `json:"sqlite_version"`
}

func Current() Info {
	return Info{
		Version:   Version,
		Commit:    Commit,
		BuildTime: BuildTime,
		GoVersion: runtime.Version(),
		SQLite:    sqlite3.SQLITE_VERSION,
	}
}
