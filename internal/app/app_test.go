package app

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/httpapi"
	"github.com/yourname/notifyrelay/internal/ids"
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
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = application.queue.Close(ctx)
	})
	if !application.Ready(context.Background()) {
		t.Fatal("application is not ready with a healthy current database")
	}
	if err := database.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready after database closed")
	}
}

func TestPrivateWebhookOptionOnlyChangesGenericProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`{"ok":true}`))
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
