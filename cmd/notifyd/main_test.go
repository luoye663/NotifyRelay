package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yourname/notifyrelay/internal/buildinfo"
	storage "github.com/yourname/notifyrelay/internal/storage/sqlite"
)

func TestVersion(t *testing.T) {
	previous := buildinfo.Current()
	buildinfo.Version, buildinfo.Commit, buildinfo.BuildTime = "1.2.3", "abc123", "2026-08-01T00:00:00Z"
	t.Cleanup(func() {
		buildinfo.Version, buildinfo.Commit, buildinfo.BuildTime = previous.Version, previous.Commit, previous.BuildTime
	})
	var stdout bytes.Buffer
	if err := execute(context.Background(), []string{"version"}, &stdout, &bytes.Buffer{}, nil); err != nil {
		t.Fatalf("execute() error = %v", err)
	}
	for _, expected := range []string{"notifyd 1.2.3", "commit: abc123", "build time: 2026-08-01T00:00:00Z"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Fatalf("version output %q does not contain %q", stdout.String(), expected)
		}
	}
}

func TestBackupCreateAndVerifyCLI(t *testing.T) {
	dataDir := t.TempDir()
	db, err := storage.Open(context.Background(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "notifyrelay-20260801T120000.db")
	var stdout bytes.Buffer
	if err := execute(context.Background(), []string{"backup", "create", "--data-dir", dataDir, "--output", output}, &stdout, &bytes.Buffer{}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "master.key is not included") {
		t.Fatal("create omitted master key warning")
	}
	stdout.Reset()
	if err := execute(context.Background(), []string{"backup", "verify", output}, &stdout, &bytes.Buffer{}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "integrity_check=ok") {
		t.Fatal("verify omitted integrity result")
	}
}

func TestBackupCommandsRequireArguments(t *testing.T) {
	for _, args := range [][]string{{"backup", "create"}, {"backup", "verify"}} {
		if err := execute(context.Background(), args, &bytes.Buffer{}, &bytes.Buffer{}, nil); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Fatalf("execute(%v) error = %v", args, err)
		}
	}
}
