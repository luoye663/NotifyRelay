package observability

import (
	"sync"
	"testing"
)

func TestMetricsRegistryIsIndependentAndConcurrent(t *testing.T) {
	left, right := NewMetrics(), NewMetrics()
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for j := 0; j < 100; j++ {
				left.ObserveHTTP("GET", "/messages/{id}", 200, .001)
				left.Deliveries.WithLabelValues("fake", "success").Inc()
			}
		}()
	}
	group.Wait()
	leftFamilies, err := left.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	rightFamilies, err := right.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if len(leftFamilies) == 0 || len(rightFamilies) == 0 {
		t.Fatal("metrics registry did not gather core metrics")
	}
	names := map[string]bool{}
	for _, family := range leftFamilies {
		names[family.GetName()] = true
	}
	for _, name := range []string{"go_goroutines", "process_cpu_seconds_total", "process_open_fds", "process_resident_memory_bytes", "notifyrelay_http_requests_total", "notifyrelay_http_request_duration_seconds", "notifyrelay_ingest_messages_total", "notifyrelay_ingest_batch_size", "notifyrelay_ingest_queue_depth", "notifyrelay_deliveries_total", "notifyrelay_delivery_duration_seconds", "notifyrelay_delivery_retries_total", "notifyrelay_queue_pending", "notifyrelay_queue_oldest_age_seconds", "notifyrelay_channel_blocked", "notifyrelay_digest_buckets_open", "notifyrelay_digest_messages_total", "notifyrelay_sqlite_write_duration_seconds", "notifyrelay_sqlite_busy_total", "notifyrelay_db_bytes", "notifyrelay_wal_bytes", "notifyrelay_disk_free_bytes", "notifyrelay_sse_connections"} {
		if !names[name] {
			t.Fatalf("metric family %s missing", name)
		}
	}
	for _, family := range leftFamilies {
		for _, metric := range family.Metric {
			for _, label := range metric.Label {
				if label.GetName() == "message_id" || label.GetName() == "error" {
					t.Fatalf("high-cardinality label %q", label.GetName())
				}
			}
		}
	}
}
