package observability

import (
	"context"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/management"
)

type runtimeTestClock struct{ now time.Time }

func (c *runtimeTestClock) Now() time.Time { return c.now }

type runtimeTestCollector struct {
	values []runtimeCounters
	index  int
}

func (c *runtimeTestCollector) Collect() runtimeCounters {
	value := c.values[c.index]
	c.index++
	return value
}

type runtimeTestStore struct {
	samples []RuntimeSample
	cutoff  time.Time
}

func (s *runtimeTestStore) RecordRuntimeSample(_ context.Context, sample RuntimeSample, cutoff time.Time) error {
	s.samples = append(s.samples, sample)
	s.cutoff = cutoff
	return nil
}
func (s *runtimeTestStore) RuntimeHistory(context.Context, time.Time, time.Duration) ([]RuntimeSample, error) {
	return s.samples, nil
}
func (s *runtimeTestStore) LatestRuntimeSample(context.Context) (RuntimeSample, error) {
	if len(s.samples) == 0 {
		return RuntimeSample{}, management.ErrNotFound
	}
	return s.samples[len(s.samples)-1], nil
}

func TestRuntimeMonitorCalculatesNormalizedDeltas(t *testing.T) {
	now := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)
	clock := &runtimeTestClock{now: now}
	store := &runtimeTestStore{}
	collector := &runtimeTestCollector{values: []runtimeCounters{
		{cpuSeconds: 10, rssBytes: 100, heapBytes: 50, gcCycles: 2, gcPauseNS: 1000},
		{cpuSeconds: 12, rssBytes: 120, heapBytes: 60, gcCycles: 5, gcPauseNS: 4500},
	}}
	monitor := NewRuntimeMonitor(store, clock, func(context.Context) (management.Settings, error) {
		return management.Settings{RuntimeSampleIntervalSeconds: 15, RuntimeHistoryRetentionHours: 24}, nil
	}, nil, nil)
	monitor.collector, monitor.logicalCPU = collector, 4
	if err := monitor.sample(context.Background()); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(10 * time.Second)
	if err := monitor.sample(context.Background()); err != nil {
		t.Fatal(err)
	}
	first, second := store.samples[0], store.samples[1]
	if first.CPUPercent != 0 || first.GCCycles != 0 || first.GCPauseNS != 0 {
		t.Fatalf("first sample has deltas: %+v", first)
	}
	if second.CPUPercent != 5 || second.GCCycles != 3 || second.GCPauseNS != 3500 || second.MemoryRSSBytes != 120 || second.MemoryHeapBytes != 60 {
		t.Fatalf("second sample = %+v", second)
	}
	if want := clock.now.Add(-24 * time.Hour); !store.cutoff.Equal(want) {
		t.Fatalf("retention cutoff = %v, want %v", store.cutoff, want)
	}
}

func TestRuntimeDashboardCapsHistoryAtRetention(t *testing.T) {
	now := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)
	clock := &runtimeTestClock{now: now}
	store := &runtimeTestStore{}
	monitor := NewRuntimeMonitor(store, clock, func(context.Context) (management.Settings, error) {
		return management.Settings{RuntimeSampleIntervalSeconds: 30, RuntimeHistoryRetentionHours: 6}, nil
	}, nil, nil)
	dashboard, err := monitor.Dashboard(context.Background(), 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Current != nil || dashboard.SampleIntervalSeconds != 30 || dashboard.RetentionHours != 6 {
		t.Fatalf("dashboard = %+v", dashboard)
	}
}
