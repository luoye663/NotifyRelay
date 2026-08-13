package observability

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"sync"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/management"
)

const (
	DefaultRuntimeSampleInterval = 15
	DefaultRuntimeRetentionHours = 168
)

type RuntimeSample struct {
	SampledAt       time.Time `json:"sampled_at"`
	MemoryRSSBytes  uint64    `json:"memory_rss_bytes"`
	MemoryHeapBytes uint64    `json:"memory_heap_bytes"`
	CPUPercent      float64   `json:"cpu_percent"`
	GCCycles        uint32    `json:"gc_cycles"`
	GCPauseNS       uint64    `json:"gc_pause_ns"`
}

type RuntimeDashboard struct {
	Current               *RuntimeSample  `json:"current,omitempty"`
	Samples               []RuntimeSample `json:"samples"`
	SampleIntervalSeconds int             `json:"sample_interval_seconds"`
	RetentionHours        int             `json:"retention_hours"`
}

type RuntimeStore interface {
	RecordRuntimeSample(context.Context, RuntimeSample, time.Time) error
	RuntimeHistory(context.Context, time.Time, time.Duration) ([]RuntimeSample, error)
	LatestRuntimeSample(context.Context) (RuntimeSample, error)
}

type runtimeCounters struct {
	cpuSeconds float64
	rssBytes   uint64
	heapBytes  uint64
	gcCycles   uint32
	gcPauseNS  uint64
}

type runtimeCollector interface {
	Collect() runtimeCounters
}

type prometheusRuntimeCollector struct{ metrics *Metrics }

func (c prometheusRuntimeCollector) Collect() runtimeCounters {
	value := runtimeCounters{}
	if c.metrics != nil {
		families, err := c.metrics.Registry.Gather()
		if err == nil {
			for _, family := range families {
				if len(family.Metric) == 0 {
					continue
				}
				switch family.GetName() {
				case "process_cpu_seconds_total":
					value.cpuSeconds = family.Metric[0].GetCounter().GetValue()
				case "process_resident_memory_bytes":
					value.rssBytes = uint64(max(0, family.Metric[0].GetGauge().GetValue()))
				}
			}
		}
	}
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	value.heapBytes = memory.HeapAlloc
	value.gcCycles = memory.NumGC
	value.gcPauseNS = memory.PauseTotalNs
	return value
}

type RuntimeMonitor struct {
	store      RuntimeStore
	clock      clock.Clock
	settings   func(context.Context) (management.Settings, error)
	collector  runtimeCollector
	logicalCPU int
	logger     *slog.Logger
	mu         sync.Mutex
	stop       chan struct{}
	done       chan struct{}
	running    bool
	previous   runtimeCounters
	previousAt time.Time
}

func NewRuntimeMonitor(store RuntimeStore, timeSource clock.Clock, settings func(context.Context) (management.Settings, error), metrics *Metrics, logger *slog.Logger) *RuntimeMonitor {
	return &RuntimeMonitor{store: store, clock: timeSource, settings: settings, collector: prometheusRuntimeCollector{metrics: metrics}, logicalCPU: max(1, runtime.NumCPU()), logger: logger}
}

func runtimeConfig(value management.Settings) (time.Duration, time.Duration) {
	interval := value.RuntimeSampleIntervalSeconds
	if interval == 0 {
		interval = DefaultRuntimeSampleInterval
	}
	retention := value.RuntimeHistoryRetentionHours
	if retention == 0 {
		retention = DefaultRuntimeRetentionHours
	}
	return time.Duration(interval) * time.Second, time.Duration(retention) * time.Hour
}

func (m *RuntimeMonitor) Start(ctx context.Context) {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	m.running, m.stop, m.done = true, make(chan struct{}), make(chan struct{})
	stop, done := m.stop, m.done
	m.mu.Unlock()
	go m.loop(ctx, stop, done)
}

func (m *RuntimeMonitor) loop(ctx context.Context, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	if err := m.sample(ctx); err != nil && m.logger != nil && ctx.Err() == nil {
		m.logger.Warn("runtime metrics sample failed", "component", "runtime_metrics", "error_code", "RUNTIME_SAMPLE_FAILED", "error", err)
	}
	for {
		settings, err := m.settings(ctx)
		if err != nil {
			settings = management.Settings{}
		}
		interval, _ := runtimeConfig(settings)
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-stop:
			timer.Stop()
			return
		case <-timer.C:
			if err := m.sample(ctx); err != nil && m.logger != nil && ctx.Err() == nil {
				m.logger.Warn("runtime metrics sample failed", "component", "runtime_metrics", "error_code", "RUNTIME_SAMPLE_FAILED", "error", err)
			}
		}
	}
}

func (m *RuntimeMonitor) sample(ctx context.Context) error {
	now := m.clock.Now().UTC()
	counters := m.collector.Collect()
	sample := RuntimeSample{SampledAt: now, MemoryRSSBytes: counters.rssBytes, MemoryHeapBytes: counters.heapBytes}
	if !m.previousAt.IsZero() {
		elapsed := now.Sub(m.previousAt).Seconds()
		if elapsed > 0 && counters.cpuSeconds >= m.previous.cpuSeconds {
			sample.CPUPercent = (counters.cpuSeconds - m.previous.cpuSeconds) / elapsed / float64(m.logicalCPU) * 100
			sample.CPUPercent = min(100, max(0, sample.CPUPercent))
		}
		if counters.gcCycles >= m.previous.gcCycles {
			sample.GCCycles = counters.gcCycles - m.previous.gcCycles
		}
		if counters.gcPauseNS >= m.previous.gcPauseNS {
			sample.GCPauseNS = counters.gcPauseNS - m.previous.gcPauseNS
		}
	}
	m.previous, m.previousAt = counters, now
	settings, err := m.settings(ctx)
	if err != nil {
		return err
	}
	_, retention := runtimeConfig(settings)
	return m.store.RecordRuntimeSample(ctx, sample, now.Add(-retention))
}

func (m *RuntimeMonitor) Dashboard(ctx context.Context, history time.Duration) (RuntimeDashboard, error) {
	settings, err := m.settings(ctx)
	if err != nil {
		return RuntimeDashboard{}, err
	}
	interval, retention := runtimeConfig(settings)
	if history <= 0 || history > retention {
		history = retention
	}
	bucket := max(interval, history/720)
	now := m.clock.Now().UTC()
	samples, err := m.store.RuntimeHistory(ctx, now.Add(-history), bucket)
	if err != nil {
		return RuntimeDashboard{}, err
	}
	current, err := m.store.LatestRuntimeSample(ctx)
	if err != nil && !errors.Is(err, management.ErrNotFound) {
		return RuntimeDashboard{}, err
	}
	var currentValue *RuntimeSample
	if err == nil {
		currentValue = &current
	}
	return RuntimeDashboard{Current: currentValue, Samples: samples, SampleIntervalSeconds: int(interval / time.Second), RetentionHours: int(retention / time.Hour)}, nil
}

func (m *RuntimeMonitor) Close(ctx context.Context) error {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return nil
	}
	close(m.stop)
	done := m.done
	m.running = false
	m.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
