package storage

import (
	"context"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/observability"
)

func TestRuntimeStoreRecordsAggregatesAndRetainsSamples(t *testing.T) {
	database := openTestDatabase(t)
	store := RuntimeStore{DB: database}
	ctx := context.Background()
	base := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)
	for index, cpu := range []float64{10, 20, 30} {
		sample := observability.RuntimeSample{SampledAt: base.Add(time.Duration(index) * time.Minute), MemoryRSSBytes: uint64(100 + index*10), MemoryHeapBytes: uint64(50 + index*10), CPUPercent: cpu, GCCycles: 1, GCPauseNS: 1000}
		if err := store.RecordRuntimeSample(ctx, sample, base.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	history, err := store.RuntimeHistory(ctx, base, 2*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].CPUPercent != 15 || history[0].GCCycles != 2 || history[0].GCPauseNS != 2000 {
		t.Fatalf("history = %+v", history)
	}
	latest, err := store.LatestRuntimeSample(ctx)
	if err != nil || latest.CPUPercent != 30 {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	if err := store.RecordRuntimeSample(ctx, observability.RuntimeSample{SampledAt: base.Add(3 * time.Minute)}, base.Add(90*time.Second)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := database.Read.QueryRowContext(ctx, `SELECT count(*) FROM runtime_metric_samples`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("retained count = %d, %v", count, err)
	}
}
