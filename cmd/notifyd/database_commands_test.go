package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateStatusUpAndDoctor(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	var output bytes.Buffer
	if err := execute(context.Background(), []string{"migrate", "status", "--data-dir", dataDir}, &output, &bytes.Buffer{}, nil); err != nil {
		t.Fatalf("migrate status error = %v", err)
	}
	if !strings.Contains(output.String(), "pending") {
		t.Fatalf("initial status = %q, want pending", output.String())
	}
	output.Reset()
	if err := execute(context.Background(), []string{"migrate", "up", "--data-dir", dataDir}, &output, &bytes.Buffer{}, nil); err != nil {
		t.Fatalf("migrate up error = %v", err)
	}
	if !strings.Contains(output.String(), "applied") {
		t.Fatalf("migrated status = %q, want applied", output.String())
	}
	output.Reset()
	if err := execute(context.Background(), []string{"doctor", "--full", "--data-dir", dataDir}, &output, &bytes.Buffer{}, nil); err != nil {
		t.Fatalf("doctor error = %v", err)
	}
	for _, expected := range []string{"sqlite_version:", "journal_mode: wal", "foreign_keys: 1", "synchronous: 2", "integrity_check: ok"} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("doctor output %q does not contain %q", output.String(), expected)
		}
	}
}
