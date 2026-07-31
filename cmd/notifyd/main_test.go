package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/yourname/notifyrelay/internal/buildinfo"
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

func TestDeferredCommandsAreExplicit(t *testing.T) {
	for _, args := range [][]string{{"doctor"}, {"migrate", "status"}, {"migrate", "up"}, {"backup", "create"}, {"backup", "verify"}} {
		err := execute(context.Background(), args, &bytes.Buffer{}, &bytes.Buffer{}, nil)
		if err == nil || !strings.Contains(err.Error(), "not implemented in current phase") {
			t.Fatalf("execute(%v) error = %v", args, err)
		}
	}
}
