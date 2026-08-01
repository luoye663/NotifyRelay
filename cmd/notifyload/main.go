package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/signal"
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
}
type bootstrapInfo struct{ Token, ChannelID string }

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
	flag.Parse()
	if cfg.rate < 1 || cfg.batch < 1 || cfg.batch > 500 || cfg.duration <= 0 || cfg.concurrency < 1 {
		return fmt.Errorf("invalid load settings")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	if cfg.token == "" {
		info, err := bootstrap(client, cfg.baseURL, cfg.routeKey)
		if err != nil {
			return fmt.Errorf("bootstrap: %w", err)
		}
		cfg.token = info.Token
		if err := acceptance(client, cfg, info.ChannelID); err != nil {
			return fmt.Errorf("acceptance: %w", err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, cfg.duration)
	defer cancel()
	interval := time.Duration(float64(time.Second) * float64(cfg.batch) / float64(cfg.rate))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	semaphore := make(chan struct{}, cfg.concurrency)
	var accepted, failed atomic.Int64
	var messageIDsMu sync.Mutex
	messageIDs := make([]string, 0, cfg.rate*int(cfg.duration/time.Second))
	var wg sync.WaitGroup
	started := time.Now()
	sequence := atomic.Int64{}
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-ticker.C:
			semaphore <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-semaphore }()
				ids, err := sendBatch(context.Background(), client, cfg, sequence.Add(int64(cfg.batch)))
				if err != nil {
					failed.Add(int64(cfg.batch))
					return
				}
				accepted.Add(int64(len(ids)))
				messageIDsMu.Lock()
				messageIDs = append(messageIDs, ids...)
				messageIDsMu.Unlock()
			}()
		}
	}
	wg.Wait()
	loadDuration := time.Since(started)
	verified, verifyErrors := verifyMessages(client, cfg, messageIDs)
	fmt.Printf("accepted=%d verified=%d errors=%d verify_errors=%d duration=%s rate=%.1f\n", accepted.Load(), verified, failed.Load(), verifyErrors, loadDuration.Round(time.Millisecond), float64(accepted.Load())/loadDuration.Seconds())
	if failed.Load() != 0 || verifyErrors != 0 || verified != accepted.Load() {
		return fmt.Errorf("load completed with %d request errors and %d verification errors", failed.Load(), verifyErrors)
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
		return nil, fmt.Errorf("batch response contains %d of %d message IDs", len(ids), cfg.batch)
	}
	return ids, nil
}

func verifyMessages(client *http.Client, cfg config, ids []string) (int64, int64) {
	var verified, failed atomic.Int64
	semaphore := make(chan struct{}, cfg.concurrency)
	var wg sync.WaitGroup
	for _, id := range ids {
		id := id
		semaphore <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-semaphore }()
			var status struct {
				MessageID string `json:"message_id"`
				Status    string `json:"status"`
			}
			if err := request(context.Background(), client, http.MethodGet, cfg.baseURL+"/api/v1/messages/"+id, cfg.token, "", nil, &status); err != nil || status.MessageID != id {
				failed.Add(1)
				return
			}
			verified.Add(1)
		}()
	}
	wg.Wait()
	return verified.Load(), failed.Load()
}

func bootstrap(client *http.Client, baseURL, loadRouteKey string) (bootstrapInfo, error) {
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
	if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/channels", "", csrf, map[string]any{"name": "notifyload fake", "provider_type": "fake", "config": map[string]any{"mode": "success", "delay_ms": 0}}, &channel); err != nil {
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
	if err := request(context.Background(), client, http.MethodPost, baseURL+"/api/admin/v1/channels/"+channel.ID+"/enable", "", csrf, map[string]any{}, &struct{}{}); err != nil {
		return bootstrapInfo{}, err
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
	verified, failed := verifyMessages(client, cfg, ids)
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
		return err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	var wrapper envelope
	if err = json.Unmarshal(payload, &wrapper); err != nil {
		return fmt.Errorf("HTTP %d invalid JSON: %w", resp.StatusCode, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if wrapper.Error != nil {
			return fmt.Errorf("HTTP %d %s: %s request_id=%s", resp.StatusCode, wrapper.Error.Code, wrapper.Error.Message, wrapper.RequestID)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if destination != nil && len(wrapper.Data) > 0 {
		if err = json.Unmarshal(wrapper.Data, destination); err != nil {
			return err
		}
	}
	return nil
}
