package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type envelope struct {
	Data      json.RawMessage                 `json:"data"`
	Error     *struct{ Code, Message string } `json:"error"`
	RequestID string                          `json:"request_id"`
}
type config struct {
	baseURL, token, routeKey string
	rate, batch, concurrency int
	duration                 time.Duration
	jsonOut, verifyMode      string
	verifySample             int
	bootstrapChannelEnabled  bool
	bootstrapMaxPending      int
	bootstrapFakeRate        float64
	bootstrapFakeBurst       int
	bootstrapFakeConcurrency int
	runAcceptance            bool
}
type bootstrapInfo struct{ Token, ChannelID string }

type latencySummary struct {
	Count int64   `json:"count"`
	Mean  float64 `json:"mean_ms"`
	P50   float64 `json:"p50_ms"`
	P95   float64 `json:"p95_ms"`
	P99   float64 `json:"p99_ms"`
	Max   float64 `json:"max_ms"`
}

type loadReport struct {
	StartedAt                string             `json:"started_at"`
	FinishedAt               string             `json:"finished_at"`
	TargetDurationSec        float64            `json:"target_duration_seconds"`
	ActualDurationSec        float64            `json:"actual_duration_seconds"`
	ConfiguredRate           int                `json:"configured_message_rate"`
	BatchSize                int                `json:"batch_size"`
	Concurrency              int                `json:"concurrency"`
	VerifyMode               string             `json:"verify_mode"`
	Requests                 int64              `json:"requests"`
	Accepted                 int64              `json:"accepted_messages"`
	Verified                 int64              `json:"verified_messages"`
	RequestErrors            int64              `json:"request_errors"`
	MessageErrors            int64              `json:"message_errors"`
	VerifyErrors             int64              `json:"verify_errors"`
	RequestRate              float64            `json:"actual_request_rate"`
	MessageRate              float64            `json:"actual_message_rate"`
	Latency                  latencySummary     `json:"request_latency"`
	HTTPStatuses             map[string]int64   `json:"http_statuses"`
	ErrorCodes               map[string]int64   `json:"error_codes"`
	BootstrapChannelEnabled  bool               `json:"bootstrap_channel_enabled"`
	BootstrapMaxPending      int                `json:"bootstrap_max_pending"`
	BootstrapFakeRate        float64            `json:"bootstrap_fake_rate"`
	BootstrapFakeBurst       int                `json:"bootstrap_fake_burst"`
	BootstrapFakeConcurrency int                `json:"bootstrap_fake_concurrency"`
	AcceptanceRun            bool               `json:"acceptance_run"`
	RetryAfter               map[string]int64   `json:"retry_after"`
	Dashboard                *dashboardSnapshot `json:"dashboard,omitempty"`
}

type dashboardSnapshot struct {
	Pending         int64  `json:"pending"`
	OldestPendingAt string `json:"oldest_pending_at,omitempty"`
	Warnings        any    `json:"warnings"`
}

type latencyHistogram struct {
	mu      sync.Mutex
	counts  []int64
	total   int64
	totalNS int64
	maxNS   int64
}

const (
	latencyBucketFactor = 1.05
	latencyBuckets      = 370
)

func newLatencyHistogram() *latencyHistogram {
	return &latencyHistogram{counts: make([]int64, latencyBuckets)}
}

func latencyBucket(duration time.Duration) int {
	if duration <= time.Microsecond {
		return 0
	}
	index := int(math.Log(float64(duration)/float64(time.Microsecond)) / math.Log(latencyBucketFactor))
	return max(0, min(latencyBuckets-1, index))
}

func latencyBucketUpper(index int) time.Duration {
	if index >= latencyBuckets-1 {
		return 60 * time.Second
	}
	return time.Duration(math.Pow(latencyBucketFactor, float64(index+1)) * float64(time.Microsecond))
}

func (h *latencyHistogram) observe(duration time.Duration) {
	h.mu.Lock()
	h.counts[latencyBucket(duration)]++
	h.total++
	h.totalNS += duration.Nanoseconds()
	h.maxNS = max(h.maxNS, duration.Nanoseconds())
	h.mu.Unlock()
}

func (h *latencyHistogram) summary() latencySummary {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := latencySummary{Count: h.total, Max: float64(h.maxNS) / float64(time.Millisecond)}
	if h.total == 0 {
		return result
	}
	result.Mean = float64(h.totalNS) / float64(h.total) / float64(time.Millisecond)
	quantile := func(fraction float64) float64 {
		wanted := int64(math.Ceil(float64(h.total) * fraction))
		var seen int64
		for index, count := range h.counts {
			seen += count
			if seen >= wanted {
				return float64(latencyBucketUpper(index)) / float64(time.Millisecond)
			}
		}
		return result.Max
	}
	result.P50, result.P95, result.P99 = quantile(.50), quantile(.95), quantile(.99)
	return result
}

type classifications struct {
	mu         sync.Mutex
	statuses   map[string]int64
	codes      map[string]int64
	retryAfter map[string]int64
}

func newClassifications() *classifications {
	return &classifications{statuses: map[string]int64{}, codes: map[string]int64{}, retryAfter: map[string]int64{}}
}

func (c *classifications) add(status int, code, retryAfter string) {
	c.mu.Lock()
	if status == 0 {
		c.statuses["transport"]++
	} else {
		c.statuses[strconv.Itoa(status)]++
	}
	if code != "" {
		c.codes[code]++
	}
	if retryAfter != "" {
		c.retryAfter[retryAfter]++
	}
	c.mu.Unlock()
}

type responseError struct {
	Status     int
	Code       string
	RetryAfter string
	Err        error
}

func (e *responseError) Error() string { return e.Err.Error() }
func (e *responseError) Unwrap() error { return e.Err }

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	var cfg config
	flag.StringVar(&cfg.baseURL, "url", "http://127.0.0.1:8080", "NotifyRelay base URL")
	flag.StringVar(&cfg.token, "token", "", "existing API token")
	flag.StringVar(&cfg.routeKey, "route-key", "load", "route key for generated load messages")
	flag.IntVar(&cfg.rate, "rate", 300, "messages per second")
	flag.DurationVar(&cfg.duration, "duration", 60*time.Second, "load duration")
	flag.IntVar(&cfg.batch, "batch-size", 1, "messages per request")
	flag.IntVar(&cfg.concurrency, "concurrency", 16, "maximum concurrent requests")
	flag.StringVar(&cfg.jsonOut, "json-out", "", "write a JSON report to this path (or - for stdout)")
	flag.StringVar(&cfg.verifyMode, "verify", "all", "verification mode: all, sample, or none")
	flag.IntVar(&cfg.verifySample, "verify-sample", 10000, "maximum IDs checked in sample mode")
	flag.BoolVar(&cfg.bootstrapChannelEnabled, "bootstrap-channel-enabled", true, "enable the bootstrapped Fake Channel")
	flag.IntVar(&cfg.bootstrapMaxPending, "bootstrap-max-pending", 0, "override max pending deliveries in a fresh test database")
	flag.Float64Var(&cfg.bootstrapFakeRate, "bootstrap-fake-rate", 10000, "bootstrapped Fake Channel messages per second")
	flag.IntVar(&cfg.bootstrapFakeBurst, "bootstrap-fake-burst", 10000, "bootstrapped Fake Channel burst")
	flag.IntVar(&cfg.bootstrapFakeConcurrency, "bootstrap-fake-concurrency", 32, "bootstrapped Fake Channel concurrency")
	flag.BoolVar(&cfg.runAcceptance, "acceptance", true, "run compatibility acceptance checks after bootstrap")
	flag.Parse()
	if cfg.rate < 1 || cfg.batch < 1 || cfg.batch > 500 || cfg.duration <= 0 || cfg.concurrency < 1 || cfg.verifySample < 1 || cfg.bootstrapFakeRate <= 0 || cfg.bootstrapFakeBurst < 1 || cfg.bootstrapFakeConcurrency < 1 || cfg.bootstrapFakeConcurrency > 64 || (cfg.bootstrapMaxPending != 0 && (cfg.bootstrapMaxPending < 100 || cfg.bootstrapMaxPending > 10000000)) || (cfg.verifyMode != "all" && cfg.verifyMode != "sample" && cfg.verifyMode != "none") {
		return fmt.Errorf("invalid load settings")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = cfg.concurrency
	transport.MaxIdleConnsPerHost = cfg.concurrency
	transport.MaxConnsPerHost = cfg.concurrency
	client := &http.Client{Timeout: 30 * time.Second, Transport: transport}
	defer transport.CloseIdleConnections()
	bootstrapped := cfg.token == ""
	if cfg.token == "" {
		info, err := bootstrap(client, cfg)
		if err != nil {
			return fmt.Errorf("bootstrap: %w", err)
		}
		cfg.token = info.Token
		if cfg.runAcceptance {
			if err := acceptance(client, cfg, info.ChannelID); err != nil {
				return fmt.Errorf("acceptance: %w", err)
			}
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, cfg.duration)
	defer cancel()
	interval := time.Duration(float64(time.Second) * float64(cfg.batch) / float64(cfg.rate))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	progress := time.NewTicker(time.Minute)
	defer progress.Stop()
	semaphore := make(chan struct{}, cfg.concurrency)
	var accepted, failedMessages, failedRequests, requests atomic.Int64
	histogram := newLatencyHistogram()
	classes := newClassifications()
	spool, err := os.CreateTemp("", "notifyload-ids-*.txt")
	if err != nil {
		return fmt.Errorf("create verification spool: %w", err)
	}
	spoolName := spool.Name()
	defer os.Remove(spoolName)
	defer spool.Close()
	var spoolMu sync.Mutex
	var spooled int64
	var wg sync.WaitGroup
	started := time.Now()
	startedAt := started.UTC()
	sequence := atomic.Int64{}
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-progress.C:
			elapsed := time.Since(started)
			fmt.Fprintf(os.Stderr, "progress elapsed=%s accepted=%d errors=%d rate=%.1f/s\n", elapsed.Round(time.Second), accepted.Load(), failedMessages.Load(), float64(accepted.Load())/elapsed.Seconds())
		case <-ticker.C:
			semaphore <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-semaphore }()
				requestStarted := time.Now()
				ids, err := sendBatch(context.Background(), client, cfg, sequence.Add(int64(cfg.batch)))
				histogram.observe(time.Since(requestStarted))
				requests.Add(1)
				if err != nil {
					failedRequests.Add(1)
					failedMessages.Add(int64(cfg.batch))
					var responseErr *responseError
					if errors.As(err, &responseErr) {
						classes.add(responseErr.Status, responseErr.Code, responseErr.RetryAfter)
					} else {
						classes.add(0, "TRANSPORT_ERROR", "")
					}
					return
				}
				classes.add(http.StatusAccepted, "", "")
				accepted.Add(int64(len(ids)))
				if cfg.verifyMode != "none" {
					spoolMu.Lock()
					for _, id := range ids {
						if cfg.verifyMode == "sample" && spooled >= int64(cfg.verifySample) {
							break
						}
						_, _ = fmt.Fprintln(spool, id)
						spooled++
					}
					spoolMu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	loadDuration := time.Since(started)
	if err := spool.Sync(); err != nil {
		return fmt.Errorf("sync verification spool: %w", err)
	}
	verified, verifyErrors, err := verifyMessages(client, cfg, spoolName)
	if err != nil {
		return err
	}
	latency := histogram.summary()
	report := loadReport{StartedAt: startedAt.Format(time.RFC3339Nano), FinishedAt: time.Now().UTC().Format(time.RFC3339Nano), TargetDurationSec: cfg.duration.Seconds(), ActualDurationSec: loadDuration.Seconds(), ConfiguredRate: cfg.rate, BatchSize: cfg.batch, Concurrency: cfg.concurrency, VerifyMode: cfg.verifyMode, Requests: requests.Load(), Accepted: accepted.Load(), Verified: verified, RequestErrors: failedRequests.Load(), MessageErrors: failedMessages.Load(), VerifyErrors: verifyErrors, RequestRate: float64(requests.Load()) / loadDuration.Seconds(), MessageRate: float64(accepted.Load()) / loadDuration.Seconds(), Latency: latency, HTTPStatuses: classes.statuses, ErrorCodes: classes.codes, BootstrapChannelEnabled: cfg.bootstrapChannelEnabled, BootstrapMaxPending: cfg.bootstrapMaxPending, BootstrapFakeRate: cfg.bootstrapFakeRate, BootstrapFakeBurst: cfg.bootstrapFakeBurst, BootstrapFakeConcurrency: cfg.bootstrapFakeConcurrency, AcceptanceRun: cfg.runAcceptance, RetryAfter: classes.retryAfter}
	if bootstrapped {
		var dashboard dashboardSnapshot
		if err := request(context.Background(), client, http.MethodGet, cfg.baseURL+"/api/admin/v1/dashboard", "", "", nil, &dashboard); err != nil {
			return fmt.Errorf("read final dashboard: %w", err)
		}
		report.Dashboard = &dashboard
	}
	fmt.Printf("accepted=%d verified=%d errors=%d verify_errors=%d duration=%s rate=%.1f request_rate=%.2f latency_p50=%.3fms latency_p95=%.3fms latency_p99=%.3fms latency_max=%.3fms verify=%s\n", report.Accepted, report.Verified, report.MessageErrors, report.VerifyErrors, loadDuration.Round(time.Millisecond), report.MessageRate, report.RequestRate, latency.P50, latency.P95, latency.P99, latency.Max, cfg.verifyMode)
	if cfg.batch > 1 {
		fmt.Printf("batch_size=%d requests=%d messages_per_second=%.1f requests_per_second=%.3f mean_batch_write=%.3fms\n", cfg.batch, report.Requests, report.MessageRate, report.RequestRate, latency.Mean)
	}
	if err := writeJSONReport(cfg.jsonOut, report); err != nil {
		return err
	}
	expectedVerified := accepted.Load()
	if cfg.verifyMode == "sample" {
		expectedVerified = spooled
	} else if cfg.verifyMode == "none" {
		expectedVerified = 0
	}
	if failedMessages.Load() != 0 || verifyErrors != 0 || verified != expectedVerified {
		return fmt.Errorf("load completed with %d message errors and %d verification errors", failedMessages.Load(), verifyErrors)
	}
	return nil
}

func writeJSONReport(path string, report loadReport) error {
	if path == "" {
		return nil
	}
	payload, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	if path == "-" {
		_, err = os.Stdout.Write(payload)
		return err
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create JSON report directory: %w", err)
	}
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		return fmt.Errorf("write JSON report: %w", err)
	}
	return nil
}

func sendBatch(ctx context.Context, client *http.Client, cfg config, end int64) ([]string, error) {
	messages := make([]map[string]any, cfg.batch)
	for index := range messages {
		messages[index] = map[string]any{"title": fmt.Sprintf("load-%d", end-int64(cfg.batch)+int64(index)+1), "content": "notifyload durable ingestion check", "route_key": cfg.routeKey, "level": "info", "metadata": map[string]any{"tool": "notifyload"}}
	}
	path := "/api/v1/messages"
	body := any(messages[0])
	if cfg.batch > 1 {
		path = "/api/v1/messages/batch"
		body = map[string]any{"atomic": true, "messages": messages}
	}
	if cfg.batch == 1 {
		var response struct {
			MessageID string `json:"message_id"`
		}
		if err := request(ctx, client, http.MethodPost, cfg.baseURL+path, cfg.token, "", body, &response); err != nil {
			return nil, err
		}
		return []string{response.MessageID}, nil
	}
	var response struct {
		Items []struct {
			MessageID string `json:"message_id"`
		} `json:"items"`
	}
	if err := request(ctx, client, http.MethodPost, cfg.baseURL+path, cfg.token, "", body, &response); err != nil {
		return nil, err
	}
	ids := make([]string, len(response.Items))
	for index, item := range response.Items {
		ids[index] = item.MessageID
	}
	if len(ids) != cfg.batch {
		return nil, &responseError{Status: http.StatusAccepted, Code: "INVALID_RESPONSE", Err: fmt.Errorf("batch response contains %d of %d message IDs", len(ids), cfg.batch)}
	}
	return ids, nil
}

func verifyMessages(client *http.Client, cfg config, spoolPath string) (int64, int64, error) {
	if cfg.verifyMode == "none" {
		return 0, 0, nil
	}
	file, err := os.Open(spoolPath)
	if err != nil {
		return 0, 0, fmt.Errorf("open verification spool: %w", err)
	}
	defer file.Close()
	var verified, failed atomic.Int64
	ids := make(chan string, cfg.concurrency*2)
	var wg sync.WaitGroup
	for range cfg.concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range ids {
				var status struct {
					MessageID string `json:"message_id"`
					Status    string `json:"status"`
				}
				if err := request(context.Background(), client, http.MethodGet, cfg.baseURL+"/api/v1/messages/"+id, cfg.token, "", nil, &status); err != nil || status.MessageID != id {
					failed.Add(1)
					continue
				}
				verified.Add(1)
			}
		}()
	}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		ids <- scanner.Text()
	}
	close(ids)
	wg.Wait()
	if err := scanner.Err(); err != nil {
		return verified.Load(), failed.Load(), fmt.Errorf("read verification spool: %w", err)
	}
	return verified.Load(), failed.Load(), nil
}

func bootstrap(client *http.Client, cfg config) (bootstrapInfo, error) {
	baseURL, loadRouteKey := cfg.baseURL, cfg.routeKey
	jar, _ := cookiejar.New(nil)
	client.Jar = jar
	passwordBytes := make([]byte, 24)
	if _, err := rand.Read(passwordBytes); err != nil {
		return bootstrapInfo{}, err
	}
	password := base64.RawURLEncoding.EncodeToString(passwordBytes)
	var setup struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/setup", "", "", map[string]any{"username": "notifyload", "password": password}, &setup); err != nil {
		return bootstrapInfo{}, fmt.Errorf("fresh local setup failed; pass --token for an initialized server: %w", err)
	}
	csrf := setup.CSRFToken
	var channel struct {
		ID string `json:"id"`
	}
	if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/channels", "", csrf, map[string]any{"name": "notifyload fake", "provider_type": "fake", "config": map[string]any{"mode": "success", "delay_ms": 0}, "rate_per_second": cfg.bootstrapFakeRate, "burst": cfg.bootstrapFakeBurst, "max_concurrency": cfg.bootstrapFakeConcurrency}, &channel); err != nil {
		return bootstrapInfo{}, err
	}
	var template struct {
		ID string `json:"id"`
	}
	if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/templates", "", csrf, map[string]any{"name": "notifyload text", "provider_type": "fake", "format": "text", "body_template": "{{ .Title }}: {{ .Content }}", "extra_template_fields": map[string]string{}, "enabled": true}, &template); err != nil {
		return bootstrapInfo{}, err
	}
	route := map[string]any{"name": "notifyload", "priority": 10, "enabled": true, "stop_on_match": true, "match": map[string]any{"all": []any{map[string]any{"field": "route_key", "op": "eq", "value": "load"}}, "any": []any{}, "none": []any{}}, "targets": []any{map[string]any{"channel_id": channel.ID, "template_id": template.ID, "enabled": true, "delivery_mode": "immediate", "delivery_priority": 0, "aggregate_max_items": 100, "aggregate_overflow": "count_only"}}}
	if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/routes", "", csrf, route, &struct{}{}); err != nil {
		return bootstrapInfo{}, err
	}
	digestRoute := map[string]any{"name": "notifyload digest", "priority": 20, "enabled": true, "stop_on_match": true, "match": map[string]any{"all": []any{map[string]any{"field": "route_key", "op": "eq", "value": "load-digest"}}, "any": []any{}, "none": []any{}}, "targets": []any{map[string]any{"channel_id": channel.ID, "template_id": template.ID, "enabled": true, "delivery_mode": "digest", "delivery_priority": 0, "aggregate_window_ms": 5000, "aggregate_key_template": "{{ .RouteKey }}", "aggregate_max_items": 100, "aggregate_overflow": "count_only"}}}
	if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/routes", "", csrf, digestRoute, &struct{}{}); err != nil {
		return bootstrapInfo{}, err
	}
	if loadRouteKey != "load" && loadRouteKey != "load-digest" {
		loadDigestRoute := map[string]any{"name": "notifyload custom digest", "priority": 15, "enabled": true, "stop_on_match": true, "match": map[string]any{"all": []any{map[string]any{"field": "route_key", "op": "eq", "value": loadRouteKey}}, "any": []any{}, "none": []any{}}, "targets": []any{map[string]any{"channel_id": channel.ID, "template_id": template.ID, "enabled": true, "delivery_mode": "digest", "delivery_priority": 0, "aggregate_window_ms": 5000, "aggregate_key_template": "{{ .RouteKey }}", "aggregate_max_items": 100, "aggregate_overflow": "count_only"}}}
		if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/routes", "", csrf, loadDigestRoute, &struct{}{}); err != nil {
			return bootstrapInfo{}, err
		}
	}
	if cfg.bootstrapMaxPending > 0 {
		settings := map[string]any{}
		if err := request(context.Background(), client, http.MethodGet, baseURL+"/api/admin/v1/settings", "", "", nil, &settings); err != nil {
			return bootstrapInfo{}, err
		}
		settings["max_pending_deliveries"] = cfg.bootstrapMaxPending
		if err := request(context.Background(), client, http.MethodPut, baseURL+"/api/admin/v1/settings", "", csrf, settings, &struct{}{}); err != nil {
			return bootstrapInfo{}, err
		}
	}
	if cfg.bootstrapChannelEnabled {
		if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/channels/"+channel.ID+"/enable", "", csrf, map[string]any{}, &struct{}{}); err != nil {
			return bootstrapInfo{}, err
		}
	}
	var token struct {
		Token string `json:"token"`
	}
	if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/api-tokens", "", csrf, map[string]any{"name": "notifyload", "scopes": []string{"messages:send", "messages:read:self", "messages:send:direct", "messages:send:routes-and-direct"}, "allowed_channel_ids": []string{channel.ID}, "default_route_key": "load", "reject_if_no_route": true, "rate_per_second": 10000, "burst": 10000}, &token); err != nil {
		return bootstrapInfo{}, err
	}
	return bootstrapInfo{Token: token.Token, ChannelID: channel.ID}, nil
}

func acceptance(client *http.Client, cfg config, channelID string) error {
	base := map[string]any{"title": "acceptance immediate", "content": "durable", "route_key": "load"}
	var first struct {
		MessageID    string `json:"message_id"`
		Status       string `json:"status"`
		Deduplicated bool   `json:"deduplicated"`
	}
	if err := requestWithHeaders(context.Background(), client, http.MethodPost, cfg.baseURL+"/api/v1/messages", cfg.token, "", base, map[string]string{"Idempotency-Key": "notifyload-acceptance"}, &first); err != nil {
		return err
	}
	var duplicate struct {
		MessageID    string `json:"message_id"`
		Deduplicated bool   `json:"deduplicated"`
	}
	if err := requestWithHeaders(context.Background(), client, http.MethodPost, cfg.baseURL+"/api/v1/messages", cfg.token, "", base, map[string]string{"Idempotency-Key": "notifyload-acceptance"}, &duplicate); err != nil {
		return err
	}
	if duplicate.MessageID != first.MessageID || !duplicate.Deduplicated {
		return fmt.Errorf("idempotency reuse was not deduplicated")
	}
	changed := map[string]any{"title": "changed", "content": "durable", "route_key": "load"}
	if err := expectStatus(client, cfg, "/api/v1/messages", changed, "notifyload-acceptance", http.StatusConflict); err != nil {
		return err
	}
	inputs := []map[string]any{{"title": "acceptance digest", "content": "durable", "route_key": "load-digest"}}
	ids := []string{first.MessageID}
	for _, input := range inputs {
		var result struct {
			MessageID string `json:"message_id"`
		}
		if err := request(context.Background(), client, http.MethodPost, cfg.baseURL+"/api/v1/messages", cfg.token, "", input, &result); err != nil {
			return err
		}
		ids = append(ids, result.MessageID)
	}
	directBody := map[string]any{"title": "acceptance direct", "content": "durable", "route_key": "load", "channel_ids": []string{channelID}}
	var directFirst struct {
		MessageID string `json:"message_id"`
	}
	if err := requestWithHeaders(context.Background(), client, http.MethodPost, cfg.baseURL+"/api/v1/messages", cfg.token, "", directBody, map[string]string{"Idempotency-Key": "notifyload-direct-options"}, &directFirst); err != nil {
		return err
	}
	var directRetry struct {
		MessageID    string `json:"message_id"`
		Deduplicated bool   `json:"deduplicated"`
	}
	if err := requestWithHeaders(context.Background(), client, http.MethodPost, cfg.baseURL+"/api/v1/messages", cfg.token, "", directBody, map[string]string{"Idempotency-Key": "notifyload-direct-options"}, &directRetry); err != nil {
		return err
	}
	if directRetry.MessageID != directFirst.MessageID || !directRetry.Deduplicated {
		return fmt.Errorf("direct option retry was not deduplicated")
	}
	if err := expectStatus(client, cfg, "/api/v1/messages?also_apply_routes=true", directBody, "notifyload-direct-options", http.StatusConflict); err != nil {
		return err
	}
	ids = append(ids, directFirst.MessageID)
	messages := make([]map[string]any, 500)
	for index := range messages {
		messages[index] = map[string]any{"title": fmt.Sprintf("acceptance-batch-%d", index), "content": "durable", "route_key": "load"}
	}
	var batch struct {
		Items []struct {
			MessageID string `json:"message_id"`
		} `json:"items"`
	}
	if err := request(context.Background(), client, http.MethodPost, cfg.baseURL+"/api/v1/messages/batch", cfg.token, "", map[string]any{"atomic": true, "messages": messages}, &batch); err != nil {
		return err
	}
	if len(batch.Items) != 500 {
		return fmt.Errorf("acceptance batch returned %d IDs", len(batch.Items))
	}
	for _, item := range batch.Items {
		ids = append(ids, item.MessageID)
	}
	temporary, err := os.CreateTemp("", "notifyload-acceptance-*.txt")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	for _, id := range ids {
		_, _ = fmt.Fprintln(temporary, id)
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	verifyCfg := cfg
	verifyCfg.verifyMode = "all"
	verified, failed, err := verifyMessages(client, verifyCfg, name)
	if err != nil {
		return err
	}
	if failed != 0 || verified != int64(len(ids)) {
		return fmt.Errorf("acceptance verified=%d errors=%d expected=%d", verified, failed, len(ids))
	}
	fmt.Printf("acceptance_accepted=%d acceptance_verified=%d idempotency_conflict=409\n", len(ids), verified)
	return nil
}

func expectStatus(client *http.Client, cfg config, path string, body any, key string, want int) error {
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, cfg.baseURL+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.token)
	req.Header.Set("Idempotency-Key", key)
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 2<<20))
	if response.StatusCode != want {
		return fmt.Errorf("idempotency conflict status=%d, want %d", response.StatusCode, want)
	}
	return nil
}

func request(ctx context.Context, client *http.Client, method, url, token, csrf string, body, destination any) error {
	return requestWithHeaders(ctx, client, method, url, token, csrf, body, nil, destination)
}
func requestWithHeaders(ctx context.Context, client *http.Client, method, url, token, csrf string, body any, headers map[string]string, destination any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return &responseError{Code: "TRANSPORT_ERROR", Err: err}
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return &responseError{Status: resp.StatusCode, Code: "RESPONSE_READ_ERROR", Err: err}
	}
	var wrapper envelope
	if err = json.Unmarshal(payload, &wrapper); err != nil {
		return &responseError{Status: resp.StatusCode, Code: "INVALID_RESPONSE", Err: fmt.Errorf("HTTP %d invalid JSON: %w", resp.StatusCode, err)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if wrapper.Error != nil {
			return &responseError{Status: resp.StatusCode, Code: wrapper.Error.Code, RetryAfter: resp.Header.Get("Retry-After"), Err: fmt.Errorf("HTTP %d %s: %s request_id=%s", resp.StatusCode, wrapper.Error.Code, wrapper.Error.Message, wrapper.RequestID)}
		}
		return &responseError{Status: resp.StatusCode, Code: "HTTP_ERROR", Err: fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	if destination != nil && len(wrapper.Data) > 0 {
		if err = json.Unmarshal(wrapper.Data, destination); err != nil {
			return err
		}
	}
	return nil
}
