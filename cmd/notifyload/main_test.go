package main

import (
	"math"
	"testing"
	"time"
)

func TestLatencyHistogramQuantiles(t *testing.T) {
	histogram := newLatencyHistogram()
	for value := 1; value <= 100; value++ {
		histogram.observe(time.Duration(value) * time.Millisecond)
	}
	summary := histogram.summary()
	if summary.Count != 100 || summary.Max != 100 {
		t.Fatalf("summary=%+v", summary)
	}
	for name, value := range map[string]float64{"p50": summary.P50, "p95": summary.P95, "p99": summary.P99} {
		want := map[string]float64{"p50": 50, "p95": 95, "p99": 99}[name]
		if value < want || value > want*latencyBucketFactor*1.01 {
			t.Fatalf("%s=%f outside bounded bucket around %f", name, value, want)
		}
	}
	if math.Abs(summary.Mean-50.5) > .001 {
		t.Fatalf("mean=%f", summary.Mean)
	}
}

func TestLatencyHistogramIsBounded(t *testing.T) {
	histogram := newLatencyHistogram()
	for range 1_000_000 {
		histogram.observe(time.Millisecond)
	}
	if len(histogram.counts) != latencyBuckets || histogram.summary().Count != 1_000_000 {
		t.Fatalf("histogram grew or lost observations")
	}
}
