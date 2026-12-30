package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/httpapi"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

func TestSignalContextShutsDownServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	database := openTestDatabase(t)
	application, err := New(logger, clock.System{}, ids.Fixed("request-id"), database, testSecretManager(t), time.UTC, false, httpapi.Config{BindLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- application.Serve(ctx, listener) }()

	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(2 * time.Second)
	for {
		response, requestErr := client.Get("http://" + listener.Addr().String() + "/healthz")
		if requestErr == nil {
			// 读完探活响应，后续指标请求可复用同一连接，避免关闭时等待未发送请求的新连接。
			_, readErr := io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			if readErr != nil {
				t.Fatal(readErr)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not become available: %v", requestErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	metricsResponse, err := client.Get("http://" + listener.Addr().String() + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	metricsBody, err := io.ReadAll(metricsResponse.Body)
	_ = metricsResponse.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notifyrelay_http_requests_total", "notifyrelay_ingest_messages_total", "notifyrelay_deliveries_total", "notifyrelay_disk_free_bytes", "notifyrelay_sse_connections"} {
		if !strings.Contains(string(metricsBody), name) {
			t.Fatalf("metrics omitted %s", name)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop after signal context cancellation")
	}
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready after shutdown")
	}
}

func TestMetricsEndpointBearerAuthentication(t *testing.T) {
	database := openTestDatabase(t)
	application, err := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), clock.System{}, ids.Fixed("metrics-req-1"), database, testSecretManager(t), time.UTC, false, httpapi.Config{
		BindLoopback: true,
		MetricsToken: "secret-metrics-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := application.server.Handler

	unauthReq := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/metrics", nil)
	unauthReq.RemoteAddr = "127.0.0.1:1000"
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized || unauthRec.Header().Get("WWW-Authenticate") != "Bearer" || !strings.Contains(unauthRec.Body.String(), `"code":"UNAUTHORIZED"`) {
		t.Fatalf("unauth metrics status=%d auth=%q body=%s", unauthRec.Code, unauthRec.Header().Get("WWW-Authenticate"), unauthRec.Body.String())
	}

	wrongReq := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/metrics", nil)
	wrongReq.RemoteAddr = "127.0.0.1:1000"
	wrongReq.Header.Set("Authorization", "Bearer wrong-token")
	wrongRec := httptest.NewRecorder()
	handler.ServeHTTP(wrongRec, wrongReq)
	if wrongRec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token metrics status=%d body=%s", wrongRec.Code, wrongRec.Body.String())
	}

	okReq := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/metrics", nil)
	okReq.RemoteAddr = "127.0.0.1:1000"
	okReq.Header.Set("Authorization", "Bearer secret-metrics-token")
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK || !strings.Contains(okRec.Body.String(), "notifyrelay_http_requests_total") {
		t.Fatalf("auth metrics status=%d body=%s", okRec.Code, okRec.Body.String())
	}
}

func openTestDatabase(t *testing.T) *storage.Database {
	t.Helper()
	database, err := storage.OpenWith(context.Background(), t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
	return database
}

func TestReadinessIncludesDatabaseHealth(t *testing.T) {
	database, err := storage.OpenWith(context.Background(), t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	application, err := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), clock.System{}, ids.Fixed("request-id"), database, testSecretManager(t), time.UTC, false, httpapi.Config{BindLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	application.ready.Store(true)
	if err := application.queue.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := application.digest.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = application.digest.Close(ctx)
		_ = application.queue.Close(ctx)
	})
	if !application.Ready(context.Background()) {
		t.Fatal("application is not ready with a healthy current database")
	}
	healthyDisk := application.disk
	application.disk = operations.NewDiskMonitor(database.Path, fixedDiskProbe{snapshot: operations.DiskSnapshot{FreeBytes: 1, TotalBytes: 100}})
	application.disk.Refresh(context.Background())
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready under critical disk protection")
	}
	application.disk = healthyDisk
	healthySettings := application.settings
	application.settings = func(context.Context) (management.Settings, error) {
		return management.Settings{MaxDatabaseBytes: 100, MinFreeDiskBytes: 1, MinFreeDiskPercent: 1}, nil
	}
	application.disk = operations.NewDiskMonitor(database.Path, fixedDiskProbe{snapshot: operations.DiskSnapshot{DatabaseBytes: 100, FreeBytes: 1000, TotalBytes: 1000}})
	application.disk.Refresh(context.Background())
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready at database size limit")
	}
	recorder := httptest.NewRecorder()
	application.server.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("database size readyz status=%d", recorder.Code)
	}
	application.settings, application.disk = healthySettings, healthyDisk
	if err := database.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready after database closed")
	}
}

func TestInjectedCriticalDiskProtectsReadinessAndIngest(t *testing.T) {
	database := openTestDatabase(t)
	probe := fixedDiskProbe{snapshot: operations.DiskSnapshot{FreeBytes: 0, TotalBytes: 100}}
	application, err := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), clock.System{}, ids.NewULIDGenerator(), database, testSecretManager(t), time.UTC, false, httpapi.Config{BindLoopback: true}, Options{DiskProbe: probe})
	if err != nil {
		t.Fatal(err)
	}
	application.ready.Store(true)
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready with injected full disk")
	}
	resultChannel := make(chan ingest.Result, 1)
	if err := application.ingest.Submit(ingest.Command{Auth: auth.TokenMetadata{ID: "token"}, Inputs: []ingest.MessageInput{{Content: "disk protection"}}, Atomic: true, ResultCh: resultChannel}); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-resultChannel:
		if !errors.Is(result.Err, ingest.ErrProtected) {
			t.Fatalf("ingest error=%v, want protected", result.Err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for protected ingest result")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := application.ingest.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

type fixedDiskProbe struct{ snapshot operations.DiskSnapshot }

func (p fixedDiskProbe) Probe(context.Context, string) operations.DiskSnapshot { return p.snapshot }

var errAcceptFailed = errors.New("listener accept failed")

type failingListener struct{}

func (failingListener) Accept() (net.Conn, error) { return nil, errAcceptFailed }
func (failingListener) Close() error              { return nil }
func (failingListener) Addr() net.Addr            { return testAddr("failing-listener") }

type testAddr string

func (a testAddr) Network() string { return "test" }
func (a testAddr) String() string  { return string(a) }

func TestServeErrorRunsCompleteIdempotentShutdown(t *testing.T) {
	var logs bytes.Buffer
	database := openTestDatabase(t)
	timeSource := &appMutableClock{now: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}
	application, err := New(slog.New(slog.NewJSONHandler(&logs, nil)), timeSource, ids.Fixed("request-id"), database, testSecretManager(t), time.UTC, false, httpapi.Config{BindLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	_, credentials, err := application.auth.Setup(context.Background(), "admin", "correct horse battery", auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	timeSource.Advance(30 * time.Second)
	if _, err := application.auth.AuthenticateSession(context.Background(), credentials.SessionToken); err != nil {
		t.Fatal(err)
	}
	var before int64
	if err := database.Read.QueryRow(`SELECT last_seen_at_ms FROM admin_sessions WHERE id=?`, credentials.Session.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	err = application.Serve(context.Background(), failingListener{})
	if !errors.Is(err, errAcceptFailed) {
		t.Fatalf("Serve error=%v", err)
	}
	if application.maintenance.Running() {
		t.Fatal("maintenance remained running after Serve error")
	}
	if !application.maintenance.Stopped() {
		t.Fatal("maintenance goroutine remained after Serve error")
	}
	if application.queue.Ready() || application.digest.Ready() || application.ingest.Ready() {
		t.Fatal("worker component remained ready after Serve error")
	}
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready after Serve error")
	}
	if count := strings.Count(logs.String(), "WAL checkpoint completed"); count != 1 {
		t.Fatalf("checkpoint log count=%d logs=%s", count, logs.String())
	}
	var after int64
	if err := database.Read.QueryRow(`SELECT last_seen_at_ms FROM admin_sessions WHERE id=?`, credentials.Session.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after <= before || after != timeSource.Now().UnixMilli() {
		t.Fatalf("session activity before=%d after=%d now=%d", before, after, timeSource.Now().UnixMilli())
	}
	if err := application.shutdown("repeat"); err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(logs.String(), "WAL checkpoint completed"); count != 1 {
		t.Fatalf("idempotent shutdown checkpoint count=%d", count)
	}
}

type appMutableClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *appMutableClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *appMutableClock) Advance(value time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(value)
	c.mu.Unlock()
}

func TestPrivateWebhookOptionChangesWebhookProvidersButNotTelegram(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`{"ok":true,"errcode":0,"code":0}`))
	}))
	defer server.Close()

	for _, allowPrivate := range []bool{false, true} {
		t.Run(map[bool]string{false: "strict", true: "private enabled"}[allowPrivate], func(t *testing.T) {
			application, err := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), clock.System{}, ids.Fixed("request-id"), openTestDatabase(t), testSecretManager(t), time.UTC, allowPrivate, httpapi.Config{BindLoopback: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = application.ingest.Close(ctx)
			})
			generic, err := application.providers.Provider("generic_webhook")
			if err != nil {
				t.Fatal(err)
			}
			result := generic.Send(context.Background(), genericLoopbackConfig(server.URL), providers.RenderedPayload{Value: map[string]any{"body": `{}`}})
			if allowPrivate && !result.Success {
				t.Fatalf("private Generic result=%+v", result)
			}
			if !allowPrivate && result.ProviderCode != "TARGET_NOT_ALLOWED" {
				t.Fatalf("strict Generic result=%+v", result)
			}
			for providerType, payload := range map[string]providers.RenderedPayload{
				"dingtalk_robot": {Value: map[string]any{"msgtype": "text", "text": map[string]any{"content": "test"}, "at": map[string]any{}}},
				"feishu_robot":   {Value: map[string]any{"msg_type": "text", "content": map[string]any{"text": "test"}}},
				"wecom_robot":    {Value: map[string]any{"msgtype": "text", "text": map[string]any{"content": "test"}}},
			} {
				provider, providerErr := application.providers.Provider(providerType)
				if providerErr != nil {
					t.Fatal(providerErr)
				}
				robotResult := provider.Send(context.Background(), map[string]any{"webhook_url": server.URL}, payload)
				if allowPrivate && !robotResult.Success {
					t.Fatalf("private %s result=%+v", providerType, robotResult)
				}
				if !allowPrivate && robotResult.ProviderCode != "TARGET_NOT_ALLOWED" {
					t.Fatalf("strict %s result=%+v", providerType, robotResult)
				}
			}

			telegramProvider, err := application.providers.Provider("telegram")
			if err != nil {
				t.Fatal(err)
			}
			telegramResult := telegramProvider.Send(context.Background(), map[string]any{"bot_token": "test-token", "chat_id": "chat", "api_base_url": server.URL}, providers.RenderedPayload{Value: map[string]any{"text": "test", "parse_mode": ""}})
			if telegramResult.ProviderCode != "TARGET_NOT_ALLOWED" {
				t.Fatalf("Telegram inherited private policy: %+v", telegramResult)
			}
		})
	}
}

func TestApplyRuntimeSettingsHotReloadsWebhookPolicy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	application, err := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), clock.System{}, ids.Fixed("request-id"), openTestDatabase(t), testSecretManager(t), time.UTC, false, httpapi.Config{BindLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := application.providers.Provider("generic_webhook")
	if err != nil {
		t.Fatal(err)
	}
	if result := provider.Send(context.Background(), genericLoopbackConfig(server.URL), providers.RenderedPayload{Value: map[string]any{"body": `{}`}}); result.ProviderCode != "TARGET_NOT_ALLOWED" {
		t.Fatalf("strict Generic result=%+v", result)
	}
	if err := application.applyRuntimeSettings(management.Settings{Timezone: "Asia/Shanghai", AllowPrivateWebhook: true}); err != nil {
		t.Fatal(err)
	}
	provider, err = application.providers.Provider("generic_webhook")
	if err != nil {
		t.Fatal(err)
	}
	if result := provider.Send(context.Background(), genericLoopbackConfig(server.URL), providers.RenderedPayload{Value: map[string]any{"body": `{}`}}); !result.Success {
		t.Fatalf("reloaded Generic result=%+v", result)
	}
}

func genericLoopbackConfig(target string) map[string]any {
	return map[string]any{"url": target, "method": "POST", "content_type": "application/json", "headers": map[string]any{}, "auth_type": "none", "body_template": "{{ .Body }}", "signature_type": "none", "signature_header": "X-Signature", "timestamp_header": "X-Timestamp", "success_statuses": "200-299", "follow_redirects": false, "timeout_ms": float64(1000)}
}

func testSecretManager(t testing.TB) *secrets.Manager {
	t.Helper()
	manager, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return manager
}
