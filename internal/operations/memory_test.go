package operations

import (
	"math"
	"os"
	"testing"
)

func TestIngestBudgetCgroupHierarchyAndOverrides(t *testing.T) {
	files := map[string]string{
		"/proc/self/cgroup":           "0::/slice/pod/main",
		"/proc/self/mountinfo":        "1 0 0:1 /slice /limits rw - cgroup2 cgroup2 rw",
		"/limits/pod/main/memory.max": "max",
		"/limits/pod/memory.max":      "268435456",
		"/limits/memory.max":          "536870912",
	}
	read := func(path string) ([]byte, error) {
		if v, ok := files[path]; ok {
			return []byte(v), nil
		}
		return nil, os.ErrNotExist
	}
	n, status := cgroupLimit(read)
	if n != 256<<20 || status != "limited" {
		t.Fatalf("v2: %d %s", n, status)
	}
	if m := memoryPolicy(n, status, 128<<20, 0); m.BudgetBytes != 32<<20 || m.Editable || m.Source != "gomemlimit" {
		t.Fatal(m)
	}
	if m := memoryPolicy(n, status, math.MaxInt64, 0); m.BudgetBytes != 48<<20 || m.Source != "cgroup" {
		t.Fatal(m)
	}
	if m := memoryPolicy(n, status, 128<<20, 80); m.BudgetBytes != 80<<20 || m.Editable || m.Source != "environment" {
		t.Fatal(m)
	}
	files["/proc/self/cgroup"] = "0::/\n5:cpu,memory:/a"
	files["/proc/self/mountinfo"] = "1 0 0:1 / /v1 rw - cgroup cgroup rw,memory,cpu"
	files["/v1/a/memory.limit_in_bytes"] = "9223372036854771712"
	files["/v1/memory.limit_in_bytes"] = "134217728"
	if n, s := cgroupLimit(read); n != 128<<20 || s != "limited" {
		t.Fatalf("v1: %d %s", n, s)
	}
	files["/v1/memory.limit_in_bytes"] = "9223372036854771712"
	if _, s := cgroupLimit(read); s != "unlimited" {
		t.Fatal(s)
	}
	delete(files, "/v1/a/memory.limit_in_bytes")
	if _, s := cgroupLimit(read); s != "unknown" {
		t.Fatal(s)
	}
}

func TestIngestBudgetShrinkDrainsExistingReservations(t *testing.T) {
	b := &IngestBudget{automatic: memoryPolicy(0, "unlimited", math.MaxInt64, 0)}
	b.Apply(64)
	old := b.Snapshot()
	if !old.Editable || old.BudgetBytes != 64<<20 || !b.TryReserve(24<<20, old.BudgetBytes) {
		t.Fatal(old)
	}
	b.Apply(16)
	if b.TryReserve(1, b.Snapshot().BudgetBytes) || !b.TryReserve(1, old.BudgetBytes) {
		t.Fatal("lost original allowance or admitted a new request")
	}
	b.Release(24<<20 + 1)
	b.Apply(0)
	if m := b.Snapshot(); m.BudgetBytes != 48<<20 || m.UsedBytes != 0 {
		t.Fatal(m)
	}
}
