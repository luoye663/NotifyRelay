package operations

import (
	"errors"
	"testing"
)

func TestDiskCriticalUsesBothThresholds(t *testing.T) {
	snapshot := DiskSnapshot{FreeBytes: 3 << 30, TotalBytes: 100 << 30}
	if !EvaluateStorage(snapshot, 5<<30, 2<<30, 10).Critical {
		t.Fatal("percent threshold did not trigger")
	}
	snapshot.FreeBytes = 11 << 30
	if EvaluateStorage(snapshot, 5<<30, 2<<30, 10).Critical {
		t.Fatal("healthy disk triggered")
	}
	snapshot.DatabaseBytes, snapshot.WALBytes = 4<<30, 1<<30
	if got := EvaluateStorage(snapshot, 5<<30, 2<<30, 10); !got.Critical || got.Reason != "database_size" {
		t.Fatalf("database protection=%+v", got)
	}
	snapshot.Err = errors.New("probe failed")
	if got := EvaluateStorage(snapshot, 5<<30, 2<<30, 10); !got.Critical || got.Reason != "probe_error" {
		t.Fatalf("probe protection=%+v", got)
	}
}
