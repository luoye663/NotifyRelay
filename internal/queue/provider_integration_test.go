package queue_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/builtin"
	"github.com/yourname/notifyrelay/internal/providers/genericwebhook"
	"github.com/yourname/notifyrelay/internal/providers/outbound"
	"github.com/yourname/notifyrelay/internal/providers/telegram"
	"github.com/yourname/notifyrelay/internal/queue"
	"github.com/yourname/notifyrelay/internal/secrets"
	"github.com/yourname/notifyrelay/internal/storage/sqlite"
)

func TestRealProvidersMovePendingThroughQueueOutcomes(t *testing.T) {
	tests := []struct {
		providerType, outcome, want string
	}{
		{"generic_webhook", "success", "succeeded"},
		{"generic_webhook", "retry", "retry"},
		{"generic_webhook", "dead", "dead"},
		{"telegram", "success", "succeeded"},
		{"telegram", "retry", "retry"},
		{"telegram", "dead", "dead"},
	}
	for _, test := range tests {
		t.Run(test.providerType+" "+test.outcome, func(t *testing.T) {
			server := httptest.NewServer(queueProviderHandler(test.providerType, test.outcome))
			defer server.Close()
			db := openQueueDB(t)
			secretManager, err := secrets.NewManager(make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			registry := providers.NewRegistry()
			registered, _ := builtin.MustRegistry().Provider(test.providerType)
			if test.providerType == "generic_webhook" {
				err = registry.Register(genericwebhook.New(registered.Definition(), genericwebhook.Options{Policy: outbound.Policy{AllowPrivate: true}}))
			} else {
				err = registry.Register(telegram.New(registered.Definition(), telegram.Options{Policy: outbound.Policy{AllowPrivate: true}, BaseURL: server.URL}))
			}
			if err != nil {
				t.Fatal(err)
			}
			secret := "stage9a-secret-" + test.providerType + "-" + test.outcome
			seedProviderQueue(t, db, secretManager, test.providerType, server.URL, secret)
			var logs bytes.Buffer
			manager := queue.NewManager(sqlite.QueueStore{DB: db}, registry, secretManager, clock.System{}, ids.NewULIDGenerator(), slog.New(slog.NewTextHandler(&logs, nil)), func(delay time.Duration) time.Duration { return delay })
			startManager(t, manager)
			waitStatus(t, db, "delivery", test.want)
			var errorMessage, excerpt string
			if err := db.Read.QueryRow(`SELECT coalesce(error_message,''),coalesce(response_excerpt,'') FROM delivery_attempts WHERE delivery_id='delivery' ORDER BY attempt_no DESC LIMIT 1`).Scan(&errorMessage, &excerpt); err != nil {
				t.Fatal(err)
			}
			for _, forbidden := range []string{secret, server.URL} {
				if strings.Contains(errorMessage, forbidden) || strings.Contains(excerpt, forbidden) || strings.Contains(logs.String(), forbidden) {
					t.Fatalf("secret leaked: error=%q excerpt=%q logs=%q", errorMessage, excerpt, logs.String())
				}
			}
		})
	}
}

func queueProviderHandler(providerType, outcome string) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		if providerType == "generic_webhook" {
			switch outcome {
			case "retry":
				writer.WriteHeader(http.StatusServiceUnavailable)
			case "dead":
				writer.WriteHeader(http.StatusBadRequest)
			default:
				_, _ = writer.Write([]byte(`{"accepted":true}`))
			}
			return
		}
		switch outcome {
		case "retry":
			writer.WriteHeader(http.StatusServiceUnavailable)
			_, _ = writer.Write([]byte(`{"ok":false,"error_code":503,"description":"down"}`))
		case "dead":
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte(`{"ok":false,"error_code":400,"description":"bad"}`))
		default:
			_, _ = writer.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
		}
	})
}

func seedProviderQueue(t *testing.T, db *sqlite.Database, manager *secrets.Manager, providerType, serverURL, secret string) {
	t.Helper()
	now := time.Now()
	var public map[string]any
	var secretValues map[string]string
	var payload string
	if providerType == "generic_webhook" {
		public = map[string]any{"method": "POST", "content_type": "application/json", "auth_type": "bearer", "body_template": "{{ .Body }}", "signature_type": "none", "signature_header": "X-Signature", "timestamp_header": "X-Timestamp", "success_statuses": "200-299", "follow_redirects": false, "timeout_ms": 1000}
		secretValues = map[string]string{"url": serverURL, "headers": `{}`, "bearer_token": secret}
		payload = `{"body":"{}"}`
	} else {
		public = map[string]any{"chat_id": "chat", "parse_mode": "", "disable_notification": false, "protect_content": false, "api_base_url": "https://api.telegram.org", "oversize_policy": "truncate"}
		secretValues = map[string]string{"bot_token": secret}
		payload = `{"parse_mode":"","text":"ready"}`
	}
	configJSON, _ := json.Marshal(public)
	if _, err := db.Write.Exec(`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES('channel','channel',?,1,?,100,10,1,1000,3,?,?)`, providerType, string(configJSON), now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	encrypted, err := manager.Encrypt(secretValues, secrets.ChannelAAD("channel", providerType))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`INSERT INTO channel_secrets(channel_id,cipher_version,nonce,ciphertext,updated_at_ms) VALUES('channel',?,?,?,?)`, encrypted.Version, encrypted.Nonce, encrypted.Ciphertext, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('message','request','body','routed',?,?,?)`, now.UnixMilli(), now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES('delivery','message','channel','normal','channel',?,1,'pending',?,'hash',3,?,?,?)`, providerType, payload, now.UnixMilli(), now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
}
