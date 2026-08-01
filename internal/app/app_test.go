package app

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/httpapi"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/operations"
	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/secrets"
	"github.com/yourname/notifyrelay/internal/storage/sqlite"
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
			_ = response.Body.Close()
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

func openTestDatabase(t *testing.T) *sqlite.Database {
	t.Helper()
	database, err := sqlite.Open(context.Background(), t.TempDir())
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
	database, err := sqlite.Open(context.Background(), t.TempDir())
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
	if err := database.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready after database closed")
	}
}

type fixedDiskProbe struct{ snapshot operations.DiskSnapshot }

func (p fixedDiskProbe) Probe(context.Context, string) operations.DiskSnapshot { return p.snapshot }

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

func genericLoopbackConfig(target string) map[string]any {
	return map[string]any{"url": target, "method": "POST", "content_type": "application/json", "headers": map[string]any{}, "auth_type": "none", "body_template": "{{ .Body }}", "signature_type": "none", "signature_header": "X-Signature", "timestamp_header": "X-Timestamp", "success_statuses": "200-299", "follow_redirects": false, "timeout_ms": float64(1000)}
}

func testSecretManager(t *testing.T) *secrets.Manager {
	t.Helper()
	manager, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return manager
}
