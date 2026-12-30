// Package notifyrelay contains assets shared by the application packages.
package notifyrelay

import "embed"

// Migrations contains all versioned SQL migrations.
//
//go:embed migrations/*.sql migrations/postgres/*.sql
var Migrations embed.FS
