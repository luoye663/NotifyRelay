// notifybench provides fixed, non-secret stage-14 operational probes.
package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	storage "github.com/yourname/notifyrelay/internal/storage/sqlite"
	_ "modernc.org/sqlite"
)

type counts struct {
	Messages                  int64            `json:"messages"`
	Deliveries                int64            `json:"deliveries"`
	Attempts                  int64            `json:"attempts"`
	PendingRetryActual        int64            `json:"pending_retry_actual"`
	PendingRetryCounter       int64            `json:"pending_retry_counter"`
	PendingCounterMatches     bool             `json:"pending_counter_matches"`
	DuplicateDeliveryMessages int64            `json:"duplicate_delivery_messages"`
	DigestBuckets             int64            `json:"digest_buckets"`
	DigestItems               int64            `json:"digest_items"`
	DigestTargets             int64            `json:"digest_targets"`
	DigestTotal               int64            `json:"digest_total"`
	DigestStored              int64            `json:"digest_stored"`
	DigestDropped             int64            `json:"digest_dropped"`
	MessagesByStatus          map[string]int64 `json:"messages_by_status"`
	DeliveriesByStatus        map[string]int64 `json:"deliveries_by_status"`
	AttemptsByOutcome         map[string]int64 `json:"attempts_by_outcome"`
	DigestBucketsByState      map[string]int64 `json:"digest_buckets_by_state"`
	ForeignKeys               int64            `json:"foreign_keys"`
	Synchronous               int64            `json:"synchronous"`
	JournalMode               string           `json:"journal_mode"`
	DatabaseBytes             int64            `json:"database_bytes"`
	WALBytes                  int64            `json:"wal_bytes"`
}

type sample struct {
	At          string             `json:"at"`
	RSSBytes    int64              `json:"rss_bytes"`
	Threads     int64              `json:"threads"`
	FDs         int                `json:"fds"`
	DBBytes     int64              `json:"db_bytes"`
	WALBytes    int64              `json:"wal_bytes"`
	Metrics     map[string]float64 `json:"metrics,omitempty"`
	ReadError   string             `json:"read_error,omitempty"`
	MetricError string             `json:"metric_error,omitempty"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: notifybench query|sample|checkpoint|hold-read")
	}
	switch args[0] {
	case "query":
		return runQuery(args[1:])
	case "sample":
		return runSample(args[1:])
	case "checkpoint":
		return runCheckpoint(args[1:])
	case "hold-read":
		return runHoldRead(args[1:])
	case "analyze":
		return runAnalyze(args[1:])
	case "profile-pending":
		return runProfilePending(args[1:])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

type pendingProfile struct {
	Plan               []string  `json:"plan"`
	Count              int64     `json:"count"`
	DurationsMS        []float64 `json:"durations_ms"`
	CounterPlan        []string  `json:"counter_plan,omitempty"`
	Counter            int64     `json:"counter,omitempty"`
	CounterDurationsMS []float64 `json:"counter_durations_ms,omitempty"`
	Invariant          bool      `json:"invariant,omitempty"`
}

func runProfilePending(args []string) error {
	flags := flag.NewFlagSet("profile-pending", flag.ContinueOnError)
	dataDir := flags.String("data-dir", "./data", "NotifyRelay data directory")
	repeat := flags.Int("repeat", 5, "number of timed count queries")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *repeat < 1 || *repeat > 100 {
		return errors.New("repeat must be between 1 and 100")
	}
	db, err := readonly(*dataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	result := pendingProfile{}
	rows, err := db.Query(`EXPLAIN QUERY PLAN SELECT count(*) FROM deliveries WHERE status IN ('pending','retry')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			rows.Close()
			return err
		}
		result.Plan = append(result.Plan, detail)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for range *repeat {
		started := time.Now()
		if err := db.QueryRow(`SELECT count(*) FROM deliveries WHERE status IN ('pending','retry')`).Scan(&result.Count); err != nil {
			return err
		}
		result.DurationsMS = append(result.DurationsMS, float64(time.Since(started))/float64(time.Millisecond))
	}
	var counterTable int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='delivery_queue_counters'`).Scan(&counterTable); err != nil {
		return err
	}
	if counterTable == 1 {
		rows, err := db.Query(`EXPLAIN QUERY PLAN SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				rows.Close()
				return err
			}
			result.CounterPlan = append(result.CounterPlan, detail)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for range *repeat {
			started := time.Now()
			if err := db.QueryRow(`SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1`).Scan(&result.Counter); err != nil {
				return err
			}
			result.CounterDurationsMS = append(result.CounterDurationsMS, float64(time.Since(started))/float64(time.Millisecond))
		}
		result.Invariant = result.Counter == result.Count
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

type trend struct {
	Samples      int     `json:"samples"`
	DurationSec  float64 `json:"duration_seconds"`
	First        float64 `json:"first"`
	Last         float64 `json:"last"`
	Minimum      float64 `json:"minimum"`
	Maximum      float64 `json:"maximum"`
	SlopePerHour float64 `json:"slope_per_hour"`
}

type trendReport struct {
	Samples     int              `json:"samples"`
	DurationSec float64          `json:"duration_seconds"`
	Full        map[string]trend `json:"full"`
	SecondHalf  map[string]trend `json:"second_half"`
}

func runAnalyze(args []string) error {
	flags := flag.NewFlagSet("analyze", flag.ContinueOnError)
	input := flags.String("input", "", "resource JSONL path")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *input == "" {
		return errors.New("input is required")
	}
	file, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer file.Close()
	var samples []sample
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var value sample
		if err := json.Unmarshal(scanner.Bytes(), &value); err != nil {
			return err
		}
		samples = append(samples, value)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if len(samples) < 2 {
		return errors.New("at least two samples are required")
	}
	report := trendReport{Samples: len(samples), Full: analyzeSamples(samples)}
	firstAt, _ := time.Parse(time.RFC3339Nano, samples[0].At)
	lastAt, _ := time.Parse(time.RFC3339Nano, samples[len(samples)-1].At)
	report.DurationSec = lastAt.Sub(firstAt).Seconds()
	report.SecondHalf = analyzeSamples(samples[len(samples)/2:])
	return json.NewEncoder(os.Stdout).Encode(report)
}

func analyzeSamples(samples []sample) map[string]trend {
	series := map[string][]float64{"rss_bytes": {}, "goroutines": {}, "fds": {}}
	times := make([]float64, len(samples))
	start, _ := time.Parse(time.RFC3339Nano, samples[0].At)
	for index, value := range samples {
		at, _ := time.Parse(time.RFC3339Nano, value.At)
		times[index] = at.Sub(start).Seconds()
		series["rss_bytes"] = append(series["rss_bytes"], float64(value.RSSBytes))
		series["goroutines"] = append(series["goroutines"], value.Metrics["go_goroutines"])
		series["fds"] = append(series["fds"], float64(value.FDs))
	}
	result := map[string]trend{}
	for name, values := range series {
		result[name] = linearTrend(times, values)
	}
	return result
}

func linearTrend(times, values []float64) trend {
	result := trend{Samples: len(values), First: values[0], Last: values[len(values)-1], Minimum: values[0], Maximum: values[0], DurationSec: times[len(times)-1]}
	var sumX, sumY, sumXX, sumXY float64
	for index, value := range values {
		x := times[index]
		sumX, sumY = sumX+x, sumY+value
		sumXX, sumXY = sumXX+x*x, sumXY+x*value
		result.Minimum, result.Maximum = min(result.Minimum, value), max(result.Maximum, value)
	}
	n := float64(len(values))
	denominator := n*sumXX - sumX*sumX
	if denominator != 0 {
		result.SlopePerHour = (n*sumXY - sumX*sumY) / denominator * 3600
	}
	return result
}

func databasePath(dataDir string) string { return filepath.Join(dataDir, storage.Filename) }

func readonly(dataDir string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", storage.VerifyDSN(databasePath(dataDir)))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, db.Ping()
}

func runQuery(args []string) error {
	flags := flag.NewFlagSet("query", flag.ContinueOnError)
	dataDir := flags.String("data-dir", "./data", "NotifyRelay data directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	db, err := readonly(*dataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	result := counts{MessagesByStatus: map[string]int64{}, DeliveriesByStatus: map[string]int64{}, AttemptsByOutcome: map[string]int64{}, DigestBucketsByState: map[string]int64{}}
	for query, destination := range map[string]*int64{
		"SELECT COUNT(*) FROM messages":          &result.Messages,
		"SELECT COUNT(*) FROM deliveries":        &result.Deliveries,
		"SELECT COUNT(*) FROM delivery_attempts": &result.Attempts,
		"SELECT COUNT(*) FROM (SELECT message_id FROM deliveries GROUP BY message_id HAVING COUNT(*)>1)": &result.DuplicateDeliveryMessages,
		"SELECT COUNT(*) FROM digest_buckets":                       &result.DigestBuckets,
		"SELECT COUNT(*) FROM digest_bucket_items":                  &result.DigestItems,
		"SELECT COUNT(*) FROM message_digest_targets":               &result.DigestTargets,
		"SELECT COALESCE(SUM(item_count),0) FROM digest_buckets":    &result.DigestTotal,
		"SELECT COALESCE(SUM(stored_count),0) FROM digest_buckets":  &result.DigestStored,
		"SELECT COALESCE(SUM(dropped_count),0) FROM digest_buckets": &result.DigestDropped,
	} {
		if err := db.QueryRow(query).Scan(destination); err != nil {
			return err
		}
	}
	if err := db.QueryRow(`SELECT count(*) FROM deliveries WHERE status IN ('pending','retry')`).Scan(&result.PendingRetryActual); err != nil {
		return err
	}
	if err := db.QueryRow(`SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1`).Scan(&result.PendingRetryCounter); err != nil {
		return err
	}
	result.PendingCounterMatches = result.PendingRetryActual == result.PendingRetryCounter
	if err := grouped(db, "SELECT status,COUNT(*) FROM messages GROUP BY status", result.MessagesByStatus); err != nil {
		return err
	}
	if err := grouped(db, "SELECT status,COUNT(*) FROM deliveries GROUP BY status", result.DeliveriesByStatus); err != nil {
		return err
	}
	if err := grouped(db, "SELECT outcome,COUNT(*) FROM delivery_attempts GROUP BY outcome", result.AttemptsByOutcome); err != nil {
		return err
	}
	if err := grouped(db, "SELECT status,COUNT(*) FROM digest_buckets GROUP BY status", result.DigestBucketsByState); err != nil {
		return err
	}
	if err := db.QueryRow("PRAGMA foreign_keys").Scan(&result.ForeignKeys); err != nil {
		return err
	}
	if err := db.QueryRow("PRAGMA synchronous").Scan(&result.Synchronous); err != nil {
		return err
	}
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&result.JournalMode); err != nil {
		return err
	}
	result.DatabaseBytes = fileSize(databasePath(*dataDir))
	result.WALBytes = fileSize(databasePath(*dataDir) + "-wal")
	return json.NewEncoder(os.Stdout).Encode(result)
}

func grouped(db *sql.DB, query string, destination map[string]int64) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var value int64
		if err := rows.Scan(&key, &value); err != nil {
			return err
		}
		destination[key] = value
	}
	return rows.Err()
}

func runCheckpoint(args []string) error {
	flags := flag.NewFlagSet("checkpoint", flag.ContinueOnError)
	dataDir := flags.String("data-dir", "./data", "NotifyRelay data directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", storage.DSN(databasePath(*dataDir), false))
	if err != nil {
		return err
	}
	defer db.Close()
	var busy, frames, checkpointed int
	if err := db.QueryRow("PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &checkpointed); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]int{"busy": busy, "log_frames": frames, "checkpointed_frames": checkpointed})
}

func runHoldRead(args []string) error {
	flags := flag.NewFlagSet("hold-read", flag.ContinueOnError)
	dataDir := flags.String("data-dir", "./data", "NotifyRelay data directory")
	duration := flags.Duration("duration", 5*time.Minute, "read transaction duration")
	if err := flags.Parse(args); err != nil {
		return err
	}
	db, err := readonly(*dataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int64
	if err := tx.QueryRow("SELECT COUNT(*) FROM messages").Scan(&count); err != nil {
		return err
	}
	fmt.Printf("read_transaction_ready messages=%d\n", count)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	timer := time.NewTimer(*duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
	return tx.Rollback()
}

func runSample(args []string) error {
	flags := flag.NewFlagSet("sample", flag.ContinueOnError)
	pid := flags.Int("pid", 0, "notifyd PID")
	dataDir := flags.String("data-dir", "./data", "NotifyRelay data directory")
	metricsURL := flags.String("metrics-url", "", "optional /metrics URL")
	interval := flags.Duration("interval", 10*time.Second, "sample interval")
	duration := flags.Duration("duration", 30*time.Minute, "sample duration")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *pid < 1 || *interval <= 0 || *duration <= 0 {
		return errors.New("pid, interval, and duration must be positive")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *duration)
	defer cancel()
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	encoder := json.NewEncoder(os.Stdout)
	for {
		value := collectSample(*pid, *dataDir, *metricsURL)
		if err := encoder.Encode(value); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func collectSample(pid int, dataDir, metricsURL string) sample {
	result := sample{At: time.Now().UTC().Format(time.RFC3339Nano), DBBytes: fileSize(databasePath(dataDir)), WALBytes: fileSize(databasePath(dataDir) + "-wal")}
	status, err := os.Open(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		result.ReadError = err.Error()
	} else {
		scanner := bufio.NewScanner(status)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) >= 2 && fields[0] == "VmRSS:" {
				result.RSSBytes, _ = strconv.ParseInt(fields[1], 10, 64)
				result.RSSBytes *= 1024
			}
			if len(fields) >= 2 && fields[0] == "Threads:" {
				result.Threads, _ = strconv.ParseInt(fields[1], 10, 64)
			}
		}
		status.Close()
	}
	if entries, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid)); err == nil {
		result.FDs = len(entries)
	} else if result.ReadError == "" {
		result.ReadError = err.Error()
	}
	if metricsURL != "" {
		result.Metrics, result.MetricError = fetchMetrics(metricsURL)
	}
	return result
}

func fetchMetrics(url string) (map[string]float64, string) {
	client := http.Client{Timeout: 5 * time.Second}
	response, err := client.Get(url)
	if err != nil {
		return nil, err.Error()
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, response.Status
	}
	wanted := map[string]bool{"go_goroutines": true, "process_cpu_seconds_total": true, "process_open_fds": true, "process_resident_memory_bytes": true, "notifyrelay_ingest_queue_depth": true, "notifyrelay_sqlite_busy_total": true, "notifyrelay_db_bytes": true, "notifyrelay_wal_bytes": true, "notifyrelay_disk_free_bytes": true, "notifyrelay_digest_buckets_open": true, "notifyrelay_digest_messages_total": true}
	values := map[string]float64{}
	scanner := bufio.NewScanner(io.LimitReader(response.Body, 4<<20))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && wanted[fields[0]] {
			values[fields[0]], _ = strconv.ParseFloat(fields[1], 64)
		}
	}
	if err := scanner.Err(); err != nil {
		return values, err.Error()
	}
	return values, ""
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}
