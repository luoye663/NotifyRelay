package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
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
	for _, expected := range []string{"notifyd 1.2.3", "commit: abc123", "build time: 2026-08-01T00:00:00Z", "Go: go1.", "SQLite: 3."} {
		if !strings.Contains(stdout.String(), expected) {
			t.Fatalf("version output %q does not contain %q", stdout.String(), expected)
		}
	}
}

func TestHealthcheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	if err := execute(context.Background(), []string{"healthcheck", "--url", server.URL + "/healthz", "--timeout", "1s"}, &bytes.Buffer{}, &bytes.Buffer{}, nil); err != nil {
		t.Fatalf("healthcheck error = %v", err)
	}
}

func TestHealthcheckRejectsUnhealthyStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	err := execute(context.Background(), []string{"healthcheck", "--url", server.URL}, &bytes.Buffer{}, &bytes.Buffer{}, nil)
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("healthcheck error = %v", err)
	}
}

func TestBackupCreateAndVerifyCLI(t *testing.T) {
	previousUmask := syscall.Umask(0o022)
	defer syscall.Umask(previousUmask)
	dataDir := t.TempDir()
	db, err := storage.Open(context.Background(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(t.TempDir(), "existing-output")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(parent, "notifyrelay-20260801T120000.db")
	var stdout bytes.Buffer
	if err := execute(context.Background(), []string{"backup", "create", "--data-dir", dataDir, "--output", output}, &stdout, &bytes.Buffer{}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "master.key is not included") {
		t.Fatal("create omitted master key warning")
	}
	if info, err := os.Stat(output); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("CLI backup mode=%v err=%v", infoMode(info), err)
	}
	if info, err := os.Stat(parent); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("CLI parent mode=%v err=%v", infoMode(info), err)
	}
	stdout.Reset()
	if err := execute(context.Background(), []string{"backup", "verify", output}, &stdout, &bytes.Buffer{}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "integrity_check=ok") {
		t.Fatal("verify omitted integrity result")
	}
}

func infoMode(info os.FileInfo) os.FileMode {
	if info == nil {
		return 0
	}
	return info.Mode().Perm()
}

func TestBackupCommandsRequireArguments(t *testing.T) {
	for _, args := range [][]string{{"backup", "create"}, {"backup", "verify"}} {
		if err := execute(context.Background(), args, &bytes.Buffer{}, &bytes.Buffer{}, nil); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Fatalf("execute(%v) error = %v", args, err)
		}
	}
}
