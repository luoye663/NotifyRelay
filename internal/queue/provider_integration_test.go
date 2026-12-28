package queue_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/providers/dingtalk"
	"github.com/luoye663/NotifyRelay/internal/providers/feishu"
	"github.com/luoye663/NotifyRelay/internal/providers/genericwebhook"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
	"github.com/luoye663/NotifyRelay/internal/providers/telegram"
	"github.com/luoye663/NotifyRelay/internal/providers/wecom"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

func TestRealProvidersMovePendingThroughQueueOutcomes(t *testing.T) {
	tests := []struct {
		providerType, outcome, want string
	}{
		{"bark", "success", "succeeded"},
		{"bark", "retry", "retry"},
		{"bark", "dead", "dead"},
		{"generic_webhook", "success", "succeeded"},
		{"generic_webhook", "retry", "retry"},
		{"generic_webhook", "dead", "dead"},
		{"telegram", "success", "succeeded"},
		{"telegram", "retry", "retry"},
		{"telegram", "dead", "dead"},
		{"dingtalk_robot", "success", "succeeded"},
		{"dingtalk_robot", "retry", "retry"},
		{"dingtalk_robot", "dead", "dead"},
		{"feishu_robot", "success", "succeeded"},
		{"feishu_robot", "retry", "retry"},
		{"feishu_robot", "dead", "dead"},
		{"wecom_robot", "success", "succeeded"},
		{"wecom_robot", "retry", "retry"},
		{"wecom_robot", "dead", "dead"},
	}
	for _, test := range tests {
		t.Run(test.providerType+" "+test.outcome, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls.Add(1)
				queueProviderHandler(test.providerType, test.outcome).ServeHTTP(writer, request)
			}))
			defer server.Close()
			db := openQueueDB(t)
			secretManager, err := secrets.NewManager(make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			registry := providers.NewRegistry()
			registered, _ := builtin.MustRegistryWithOptions(builtin.RegistryOptions{AllowPrivateWebhookTargets: true}).Provider(test.providerType)
			switch test.providerType {
			case "bark":
				err = registry.Register(registered)
			case "generic_webhook":
				err = registry.Register(genericwebhook.New(registered.Definition(), genericwebhook.Options{Policy: outbound.Policy{AllowPrivate: true}}))
			case "telegram":
				err = registry.Register(telegram.New(registered.Definition(), telegram.Options{Policy: outbound.Policy{AllowPrivate: true}, BaseURL: server.URL}))
			case "dingtalk_robot":
				err = registry.Register(dingtalk.New(registered.Definition(), dingtalk.Options{Policy: outbound.Policy{AllowPrivate: true}}))
			case "feishu_robot":
				err = registry.Register(feishu.New(registered.Definition(), feishu.Options{Policy: outbound.Policy{AllowPrivate: true}}))
			case "wecom_robot":
				err = registry.Register(wecom.New(registered.Definition(), wecom.Options{Policy: outbound.Policy{AllowPrivate: true}}))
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
			if actual := calls.Load(); actual != 1 {
				t.Fatalf("provider calls=%d, want 1", actual)
			}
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
		if providerType == "bark" {
			switch outcome {
			case "retry":
				writer.Header().Set("Retry-After", "10")
				_, _ = writer.Write([]byte(`{"code":429}`))
			case "dead":
				_, _ = writer.Write([]byte(`{"code":400,"message":"stage9a-secret-bark-dead"}`))
			default:
				_, _ = writer.Write([]byte(`{"code":200}`))
			}
			return
		}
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
		if providerType == "dingtalk_robot" {
			switch outcome {
			case "retry":
				_, _ = writer.Write([]byte(`{"errcode":410100,"errmsg":"limited"}`))
			case "dead":
				_, _ = writer.Write([]byte(`{"errcode":310000,"errmsg":"invalid signature"}`))
			default:
				_, _ = writer.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
			}
			return
		}
		if providerType == "feishu_robot" {
			switch outcome {
			case "retry":
				_, _ = writer.Write([]byte(`{"code":11232,"msg":"limited"}`))
			case "dead":
				_, _ = writer.Write([]byte(`{"code":19021,"msg":"invalid signature"}`))
			default:
				_, _ = writer.Write([]byte(`{"code":0,"msg":"success"}`))
			}
			return
		}
		if providerType == "wecom_robot" {
			switch outcome {
			case "retry":
				_, _ = writer.Write([]byte(`{"errcode":45009,"errmsg":"limited"}`))
			case "dead":
				_, _ = writer.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook"}`))
			default:
				_, _ = writer.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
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
	if providerType == "bark" {
		public = map[string]any{"server_url": serverURL, "level": "active", "oversize_policy": "truncate"}
		secretValues = map[string]string{"device_key": secret}
		payload = `{"body":"ready"}`
	} else if providerType == "generic_webhook" {
		public = map[string]any{"method": "POST", "content_type": "application/json", "auth_type": "bearer", "body_template": "{{ .Body }}", "signature_type": "none", "signature_header": "X-Signature", "timestamp_header": "X-Timestamp", "success_statuses": "200-299", "follow_redirects": false, "timeout_ms": 1000}
		secretValues = map[string]string{"url": serverURL, "headers": `{}`, "bearer_token": secret}
		payload = `{"body":"{}"}`
	} else if providerType == "telegram" {
		public = map[string]any{"chat_id": "chat", "parse_mode": "", "disable_notification": false, "protect_content": false, "api_base_url": "https://api.telegram.org", "oversize_policy": "truncate"}
		secretValues = map[string]string{"bot_token": secret}
		payload = `{"parse_mode":"","text":"ready"}`
	} else {
		public = map[string]any{"message_type": "text", "oversize_policy": "truncate"}
		secretValues = map[string]string{"webhook_url": serverURL + "?credential=" + secret}
		switch providerType {
		case "dingtalk_robot":
			public["at_mobiles"], public["at_user_ids"], public["at_all"] = []string{}, []string{}, false
			secretValues["sign_secret"] = secret
			payload = `{"at":{"atMobiles":[],"atUserIds":[],"isAtAll":false},"msgtype":"text","text":{"content":"ready"}}`
		case "feishu_robot":
			public["locale"] = "zh_cn"
			secretValues["sign_secret"] = secret
			payload = `{"content":{"text":"ready"},"msg_type":"text"}`
		case "wecom_robot":
			public["mentioned_list"], public["mentioned_mobile_list"] = []string{}, []string{}
			payload = `{"msgtype":"text","text":{"content":"ready","mentioned_list":[],"mentioned_mobile_list":[]}}`
		}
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
