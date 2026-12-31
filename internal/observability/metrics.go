package observability

import (
	"net/http"
	"strconv"

	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metrics struct {
	Registry         *prometheus.Registry
	HTTPRequests     *prometheus.CounterVec
	HTTPDuration     *prometheus.HistogramVec
	IngestMessages   prometheus.Counter
	IngestBatch      prometheus.Histogram
	IngestDepth      prometheus.Gauge
	IngestStage      *prometheus.HistogramVec
	IngestRejected   *prometheus.CounterVec
	Deliveries       *prometheus.CounterVec
	DeliveryDuration *prometheus.HistogramVec
	DeliveryRetries  *prometheus.CounterVec
	CombinedCycles   prometheus.Counter
	RefillClaims     prometheus.Counter
	QueueStage       *prometheus.HistogramVec
	QueuePending     *prometheus.GaugeVec
	QueueOldest      *prometheus.GaugeVec
	QueueExpired     prometheus.Counter
	QueueExpiryLag   prometheus.Gauge
	ChannelBlocked   *prometheus.GaugeVec
	DigestOpen       prometheus.Gauge
	DigestMessages   prometheus.Counter
	DatabaseWrite    prometheus.Histogram
	SQLiteBusy       prometheus.Counter
	DBBytes          prometheus.Gauge
	WALBytes         prometheus.Gauge
	DiskFree         prometheus.Gauge
	SSEConnections   prometheus.Gauge
	SchedulerWakeups *prometheus.CounterVec
	SchedulerRuns    *prometheus.CounterVec
}

func NewMetrics() *Metrics {
	return NewDatabaseMetrics(config.SQLite)
}

func NewDatabaseMetrics(driver string) *Metrics {
	m := &Metrics{Registry: prometheus.NewRegistry()}
	m.HTTPRequests = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_http_requests_total", Help: "HTTP requests by stable route."}, []string{"method", "status", "route"})
	m.HTTPDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "notifyrelay_http_request_duration_seconds", Help: "HTTP request duration.", Buckets: prometheus.DefBuckets}, []string{"method", "route"})
	m.IngestMessages = prometheus.NewCounter(prometheus.CounterOpts{Name: "notifyrelay_ingest_messages_total", Help: "Messages accepted by ingest."})
	m.IngestBatch = prometheus.NewHistogram(prometheus.HistogramOpts{Name: "notifyrelay_ingest_batch_size", Help: "Ingest batch sizes.", Buckets: []float64{1, 10, 50, 100, 200, 500}})
	m.IngestRejected = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_ingest_memory_rejected_total", Help: "Rejected commands by request size or shared budget pressure."}, []string{"reason"})
	for _, reason := range []string{"request", "busy"} {
		m.IngestRejected.WithLabelValues(reason)
	}
	m.IngestStage = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "notifyrelay_ingest_stage_duration_seconds", Help: "Ingest queue wait, routing and rendering per command, or persistence per transaction.", Buckets: prometheus.ExponentialBuckets(0.00001, 2, 21)}, []string{"stage"})
	m.IngestDepth = prometheus.NewGauge(prometheus.GaugeOpts{Name: "notifyrelay_ingest_queue_depth", Help: "Commands waiting in ingest."})
	m.Deliveries = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_deliveries_total", Help: "Delivery outcomes."}, []string{"provider", "status"})
	m.DeliveryDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "notifyrelay_delivery_duration_seconds", Help: "Provider delivery duration.", Buckets: prometheus.DefBuckets}, []string{"provider"})
	m.DeliveryRetries = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_delivery_retries_total", Help: "Retry outcomes by controlled reason."}, []string{"provider", "reason"})
	m.CombinedCycles = prometheus.NewCounter(prometheus.CounterOpts{Name: "notifyrelay_queue_combined_cycles_total", Help: "Committed completion and claim transactions."})
	m.RefillClaims = prometheus.NewCounter(prometheus.CounterOpts{Name: "notifyrelay_queue_refill_claims_total", Help: "Deliveries claimed during completion."})
	m.QueueStage = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "notifyrelay_queue_stage_duration_seconds", Help: "Wall time per claim transaction, provider call or completion batch.", Buckets: prometheus.ExponentialBuckets(0.0001, 2, 18)}, []string{"stage"})
	m.QueuePending = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "notifyrelay_queue_pending", Help: "Pending deliveries by channel."}, []string{"channel_id"})
	m.QueueOldest = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "notifyrelay_queue_oldest_age_seconds", Help: "Oldest pending delivery age."}, []string{"channel_id"})
	m.QueueExpired = prometheus.NewCounter(prometheus.CounterOpts{Name: "notifyrelay_queue_expired_total", Help: "Pending or retry deliveries cancelled by the expiry worker."})
	m.QueueExpiryLag = prometheus.NewGauge(prometheus.GaugeOpts{Name: "notifyrelay_queue_expiry_lag_seconds", Help: "Age past expiration of the oldest waiting delivery at the last expiry check."})
	m.ChannelBlocked = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "notifyrelay_channel_blocked", Help: "Whether a channel is blocked."}, []string{"channel_id"})
	m.DigestOpen = prometheus.NewGauge(prometheus.GaugeOpts{Name: "notifyrelay_digest_buckets_open", Help: "Open digest buckets."})
	m.DigestMessages = prometheus.NewCounter(prometheus.CounterOpts{Name: "notifyrelay_digest_messages_total", Help: "Messages assigned to digests."})
	writeName := "notifyrelay_sqlite_write_duration_seconds"
	if driver == config.Postgres {
		writeName = "notifyrelay_postgres_write_duration_seconds"
	}
	m.DatabaseWrite = prometheus.NewHistogram(prometheus.HistogramOpts{Name: writeName, Help: "Ingest write transaction duration.", Buckets: prometheus.DefBuckets})
	m.SQLiteBusy = prometheus.NewCounter(prometheus.CounterOpts{Name: "notifyrelay_sqlite_busy_total", Help: "SQLite busy errors."})
	m.DBBytes = prometheus.NewGauge(prometheus.GaugeOpts{Name: "notifyrelay_db_bytes", Help: "Application database bytes excluding WAL."})
	m.WALBytes = prometheus.NewGauge(prometheus.GaugeOpts{Name: "notifyrelay_wal_bytes", Help: "SQLite WAL bytes."})
	m.DiskFree = prometheus.NewGauge(prometheus.GaugeOpts{Name: "notifyrelay_disk_free_bytes", Help: "Free bytes on the data filesystem."})
	m.SSEConnections = prometheus.NewGauge(prometheus.GaugeOpts{Name: "notifyrelay_sse_connections", Help: "Current SSE connections."})
	m.SchedulerWakeups = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_scheduler_wakeups_total", Help: "Scheduler wakeups by component and bounded reason."}, []string{"component", "reason"})
	m.SchedulerRuns = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_scheduler_runs_total", Help: "Scheduler runs by component and bounded outcome."}, []string{"component", "outcome"})
	m.Registry.MustRegister(prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}), m.HTTPRequests, m.HTTPDuration, m.IngestMessages, m.IngestBatch, m.IngestDepth, m.IngestStage, m.IngestRejected, m.Deliveries, m.DeliveryDuration, m.DeliveryRetries, m.QueueStage, m.CombinedCycles, m.RefillClaims, m.QueuePending, m.QueueOldest, m.QueueExpired, m.QueueExpiryLag, m.ChannelBlocked, m.DigestOpen, m.DigestMessages, m.DatabaseWrite, m.DBBytes, m.DiskFree, m.SSEConnections, m.SchedulerWakeups, m.SchedulerRuns)
	if driver != config.Postgres {
		m.Registry.MustRegister(m.SQLiteBusy, m.WALBytes)
	}
	// Vector families need one bounded zero-valued series to be visible before
	// the first channel or provider is configured.
	m.Deliveries.WithLabelValues("none", "none").Add(0)
	m.DeliveryDuration.WithLabelValues("none")
	m.DeliveryRetries.WithLabelValues("none", "none").Add(0)
	m.QueuePending.WithLabelValues("none").Set(0)
	m.QueueOldest.WithLabelValues("none").Set(0)
	m.ChannelBlocked.WithLabelValues("none").Set(0)
	for _, component := range []string{"queue", "digest"} {
		m.SchedulerWakeups.WithLabelValues(component, "notify").Add(0)
		m.SchedulerRuns.WithLabelValues(component, "idle").Add(0)
	}
	return m
}

func (m *Metrics) TrackIngestMemory(b *operations.IngestBudget) {
	m.Registry.MustRegister(
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "notifyrelay_ingest_memory_budget_bytes", Help: "Effective memory budget for new requests."}, func() float64 { return float64(b.Snapshot().BudgetBytes) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "notifyrelay_ingest_memory_used_bytes", Help: "Estimated memory reserved for in-flight requests."}, func() float64 { return float64(b.Snapshot().UsedBytes) }),
	)
}

func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
}

func (m *Metrics) ObserveHTTP(method, route string, status int, seconds float64) {
	if route == "" {
		route = "unmatched"
	}
	m.HTTPRequests.WithLabelValues(method, strconv.Itoa(status), route).Inc()
	m.HTTPDuration.WithLabelValues(method, route).Observe(seconds)
}
