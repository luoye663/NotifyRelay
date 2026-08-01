package operations

import "testing"

func TestDiskCriticalUsesBothThresholds(t *testing.T) {
	snapshot := DiskSnapshot{FreeBytes: 3 << 30, TotalBytes: 100 << 30}
	if !DiskCritical(snapshot, 2<<30, 10) {
		t.Fatal("percent threshold did not trigger")
	}
	snapshot.FreeBytes = 11 << 30
	if DiskCritical(snapshot, 2<<30, 10) {
		t.Fatal("healthy disk triggered")
	}
}
