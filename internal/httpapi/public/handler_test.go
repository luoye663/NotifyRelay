package public

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/routing"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
	"github.com/luoye663/NotifyRelay/internal/templates"
)

func TestSimplePushGETAndPOST(t *testing.T) {
	tests := []struct {
		name   string
		method string
		bearer bool
	}{
		{name: "get query token", method: http.MethodGet},
		{name: "post bearer token", method: http.MethodPost, bearer: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler, db, token := newHTTPIngestHarness(t, 1000)
			values := url.Values{"title": {"部署完成"}, "content": {"服务已恢复"}, "route_key": {"immediate"}}
			if !test.bearer {
				values.Set("token", token)
			}
			bearerToken := ""
			if test.bearer {
				bearerToken = token
			}
			response := performSimplePush(handler, test.method, values, bearerToken)
			if response.Code != http.StatusAccepted {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control=%q", response.Header().Get("Cache-Control"))
			}
			if strings.Contains(response.Body.String(), token) {
				t.Fatal("response exposed API token")
			}
			var title, content, routeKey string
			if err := db.Read.QueryRow(`SELECT title,content,route_key FROM messages`).Scan(&title, &content, &routeKey); err != nil {
				t.Fatal(err)
			}
			if title != "部署完成" || content != "服务已恢复" || routeKey != "immediate" {
				t.Fatalf("persisted title=%q content=%q route_key=%q", title, content, routeKey)
			}
		})
	}
}

func TestSimplePushUsesTokenDefaultRoute(t *testing.T) {
	handler, db, token := newHTTPIngestHarness(t, 1000)
	if _, err := db.Write.Exec(`UPDATE api_tokens SET default_route_key='immediate' WHERE id='token'`); err != nil {
		t.Fatal(err)
	}
	response := performSimplePush(handler, http.MethodPost, url.Values{"token": {token}, "content": {"body"}}, "")
	if response.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	var routeKey string
	if err := db.Read.QueryRow(`SELECT route_key FROM messages`).Scan(&routeKey); err != nil {
		t.Fatal(err)
	}
	if routeKey != "immediate" {
		t.Fatalf("route_key=%q", routeKey)
	}
}

func TestSimplePushTokenSources(t *testing.T) {
	handler, _, token := newHTTPIngestHarness(t, 1000)
	equal := performSimplePush(handler, http.MethodPost, url.Values{"token": {token}, "content": {"body"}, "route_key": {"immediate"}}, token)
	if equal.Code != http.StatusAccepted {
		t.Fatalf("equal tokens status=%d body=%s", equal.Code, equal.Body.String())
	}
	mismatch := performSimplePush(handler, http.MethodGet, url.Values{"token": {token}, "content": {"body"}}, token+"-other")
	if mismatch.Code != http.StatusBadRequest || !strings.Contains(mismatch.Body.String(), `"code":"INVALID_PARAMS"`) {
		t.Fatalf("mismatch status=%d body=%s", mismatch.Code, mismatch.Body.String())
	}
	missing := performSimplePush(handler, http.MethodGet, url.Values{"content": {"body"}}, "")
	if missing.Code != http.StatusUnauthorized || !strings.Contains(missing.Body.String(), `"code":"INVALID_TOKEN"`) {
		t.Fatalf("missing status=%d body=%s", missing.Code, missing.Body.String())
	}
}

func TestSimplePushRequiresSendScope(t *testing.T) {
	handler, db, token := newHTTPIngestHarness(t, 1000)
	if _, err := db.Write.Exec(`UPDATE api_tokens SET scopes_json='["messages:read:self"]' WHERE id='token'`); err != nil {
		t.Fatal(err)
	}
	response := performSimplePush(handler, http.MethodPost, url.Values{"token": {token}, "content": {"body"}}, "")
	if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), `"code":"SCOPE_DENIED"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestSimplePushRejectsInvalidParameters(t *testing.T) {
	handler, _, token := newHTTPIngestHarness(t, 1000)
	tests := []struct {
		name        string
		method      string
		values      url.Values
		contentType string
		wantStatus  int
		wantCode    string
	}{
		{name: "missing content", method: http.MethodGet, values: url.Values{"token": {token}}, wantStatus: http.StatusUnprocessableEntity, wantCode: "VALIDATION_FAILED"},
		{name: "empty content", method: http.MethodPost, values: url.Values{"token": {token}, "content": {""}}, wantStatus: http.StatusUnprocessableEntity, wantCode: "VALIDATION_FAILED"},
		{name: "unknown parameter", method: http.MethodGet, values: url.Values{"token": {token}, "content": {"body"}, "level": {"error"}}, wantStatus: http.StatusBadRequest, wantCode: "INVALID_PARAMS"},
		{name: "duplicate parameter", method: http.MethodGet, values: url.Values{"token": {token}, "content": {"first", "second"}}, wantStatus: http.StatusBadRequest, wantCode: "INVALID_PARAMS"},
		{name: "wrong content type", method: http.MethodPost, values: url.Values{"token": {token}, "content": {"body"}}, contentType: "application/json", wantStatus: http.StatusUnsupportedMediaType, wantCode: "UNSUPPORTED_MEDIA_TYPE"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var request *http.Request
			if test.method == http.MethodGet {
				request = httptest.NewRequest(test.method, "/push?"+test.values.Encode(), nil)
			} else {
				request = httptest.NewRequest(test.method, "/push", strings.NewReader(test.values.Encode()))
				contentType := test.contentType
				if contentType == "" {
					contentType = "application/x-www-form-urlencoded"
				}
				request.Header.Set("Content-Type", contentType)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus || !strings.Contains(response.Body.String(), `"code":"`+test.wantCode+`"`) {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control=%q", response.Header().Get("Cache-Control"))
			}
		})
	}
}

func performSimplePush(handler http.Handler, method string, values url.Values, bearerToken string) *httptest.ResponseRecorder {
	var request *http.Request
	if method == http.MethodGet {
		request = httptest.NewRequest(method, "/push?"+values.Encode(), nil)
	} else {
		request = httptest.NewRequest(method, "/push", strings.NewReader(values.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if bearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestTemplateRenderErrorIsUnprocessable(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/messages", nil)
	recorder := httptest.NewRecorder()
	writeIngestError(recorder, request, fmt.Errorf("%w: variable Content123 is required", ingest.ErrTemplateRender))
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), `"code":"TEMPLATE_RENDER_FAILED"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestDirectIdempotencyIncludesAlsoApplyRoutes(t *testing.T) {
	handler, db, token := newHTTPIngestHarness(t, 1000)
	body := []byte(`{"title":"direct","content":"body","route_key":"immediate","channel_ids":["channel"]}`)
	first := performPublicRequest(handler, token, "/messages", body, "direct-options")
	if first.Code != http.StatusAccepted {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body.String())
	}
	var firstEnvelope struct {
		Data struct {
			MessageID    string `json:"message_id"`
			Deduplicated bool   `json:"deduplicated"`
		} `json:"data"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &firstEnvelope); err != nil {
		t.Fatal(err)
	}
	retry := performPublicRequest(handler, token, "/messages", body, "direct-options")
	if retry.Code != http.StatusAccepted {
		t.Fatalf("retry status=%d body=%s", retry.Code, retry.Body.String())
	}
	var retryEnvelope struct {
		Data struct {
			MessageID    string `json:"message_id"`
			Deduplicated bool   `json:"deduplicated"`
		} `json:"data"`
	}
	if err := json.Unmarshal(retry.Body.Bytes(), &retryEnvelope); err != nil {
		t.Fatal(err)
	}
	if retryEnvelope.Data.MessageID != firstEnvelope.Data.MessageID || !retryEnvelope.Data.Deduplicated {
		t.Fatalf("retry response=%s", retry.Body.String())
	}
	changed := performPublicRequest(handler, token, "/messages?also_apply_routes=true", body, "direct-options")
	if changed.Code != http.StatusConflict {
		t.Fatalf("changed option status=%d body=%s", changed.Code, changed.Body.String())
	}
	var messages, deliveries, digests int
	if err := db.Read.QueryRow(`SELECT (SELECT count(*) FROM messages),(SELECT count(*) FROM deliveries),(SELECT count(*) FROM message_digest_targets)`).Scan(&messages, &deliveries, &digests); err != nil {
		t.Fatal(err)
	}
	if messages != 1 || deliveries != 1 || digests != 0 {
		t.Fatalf("persisted messages=%d deliveries=%d digests=%d", messages, deliveries, digests)
	}
}

func TestAtomicBatch500ThroughPublicHandler(t *testing.T) {
	handler, db, token := newHTTPIngestHarness(t, 1000)
	messages := make([]map[string]any, 500)
	for index := range messages {
		messages[index] = map[string]any{"title": fmt.Sprintf("http-batch-%d", index), "content": "body", "route_key": "immediate"}
	}
	body, err := json.Marshal(map[string]any{"atomic": true, "messages": messages})
	if err != nil {
		t.Fatal(err)
	}
	response := performPublicRequest(handler, token, "/messages/batch", body, "")
	if response.Code != http.StatusAccepted {
		t.Fatalf("batch status=%d body=%s", response.Code, response.Body.String())
	}
	var envelope struct {
		Data struct {
			Items []ingest.MessageResult `json:"items"`
		} `json:"data"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Data.Items) != 500 {
		t.Fatalf("batch items=%d", len(envelope.Data.Items))
	}
	var count int
	if err = db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 500 {
		t.Fatalf("message count=%d err=%v", count, err)
	}
}

func newHTTPIngestHarness(t *testing.T, burst int) (http.Handler, *storage.Database, string) {
	t.Helper()
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	token := "nr_live_public-handler-test"
	hash := sha256.Sum256([]byte(token))
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	stamp := now.UnixMilli()
	statements := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO api_tokens(id,name,token_prefix,token_hash,scopes_json,allowed_channel_ids_json,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('token','public','prefix',?,'["messages:send","messages:read:self","messages:send:direct","messages:send:routes-and-direct"]','["channel"]',10000,?,?,?)`, []any{hash[:], burst, stamp, stamp}},
		{`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES('channel','Fake','fake',1,'{"mode":"success","delay_ms":0}',100,100,1,15000,3,?,?)`, []any{stamp, stamp}},
		{`INSERT INTO message_templates(id,name,provider_type,format,body_template,extra_template_json,version,enabled,is_builtin,created_at_ms,updated_at_ms) VALUES('template','Fake text','fake','text','{{ .Title }}: {{ .Content }}','{}',1,1,0,?,?)`, []any{stamp, stamp}},
		{`INSERT INTO routing_rules(id,name,priority,enabled,stop_on_match,match_json,created_at_ms,updated_at_ms) VALUES('immediate','Immediate',10,1,1,'{"all":[{"field":"route_key","op":"eq","value":"immediate"}]}',?,?)`, []any{stamp, stamp}},
		{`INSERT INTO routing_rule_targets(id,rule_id,channel_id,template_id,enabled,delivery_mode,delivery_priority,aggregate_max_items,aggregate_overflow,created_at_ms,updated_at_ms) VALUES('target-immediate','immediate','channel','template',1,'immediate',0,100,'count_only',?,?)`, []any{stamp, stamp}}}
	for _, statement := range statements {
		if _, err = db.Write.Exec(statement.query, statement.args...); err != nil {
			t.Fatalf("seed public handler: %v", err)
		}
	}
	routeStore := storage.RouteStore{DB: db}
	registry := routing.NewRegistry(routeStore)
	if err = registry.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	writer := ingest.NewWriter(storage.IngestStore{DB: db}, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), ingest.QueueCapacity)
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := writer.Close(closeCtx); err != nil {
			t.Errorf("close writer: %v", err)
		}
	})
	authService := auth.NewService(storage.AuthStore{DB: db}, clock.Fixed{Time: now}, ids.NewULIDGenerator())
	return New(authService, writer, clock.Fixed{Time: now}).Routes(), db, token
}

func performPublicRequest(handler http.Handler, token, path string, body []byte, idempotencyKey string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestFullWriterQueueReturns503WithoutFalse202(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	value := "nr_live_queue-test"
	hash := sha256.Sum256([]byte(value))
	now := time.Now().UnixMilli()
	if _, err = db.Write.Exec(`INSERT INTO api_tokens(id,name,token_prefix,token_hash,scopes_json,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('token','queue','prefix',?,'["messages:send"]',1000,1000,?,?)`, hash[:], now, now); err != nil {
		t.Fatal(err)
	}
	store := &httpBlockingStore{started: make(chan struct{}), release: make(chan struct{})}
	registry := routing.NewRegistry(httpEmptyLoader{})
	_ = registry.Reload(ctx)
	writer := ingest.NewWriter(store, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.System{}, ids.NewULIDGenerator(), 1)
	defer writer.Close(ctx)
	handler := New(auth.NewService(storage.AuthStore{DB: db}, clock.System{}, ids.NewULIDGenerator()), writer, clock.System{}).Routes()
	request := func() int {
		req := httptest.NewRequest(http.MethodPost, "/messages", strings.NewReader(`{"content":"body"}`))
		req.Header.Set("Authorization", "Bearer "+value)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response.Code
	}
	first := make(chan int, 1)
	go func() { first <- request() }()
	<-store.started
	second := make(chan int, 1)
	go func() { second <- request() }()
	time.Sleep(10 * time.Millisecond)
	if status := request(); status != http.StatusServiceUnavailable {
		t.Fatalf("full queue status=%d, want 503", status)
	}
	close(store.release)
	if status := <-first; status != http.StatusAccepted {
		t.Fatalf("first status=%d", status)
	}
	if status := <-second; status != http.StatusAccepted {
		t.Fatalf("second status=%d", status)
	}
}

func TestProtectedIngestReturnsExplicit503(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/messages", nil)
	writeIngestError(recorder, request, ingest.ErrProtected)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503", recorder.Code)
	}
	if recorder.Header().Get("Retry-After") != "1" {
		t.Fatalf("Retry-After=%q, want 1", recorder.Header().Get("Retry-After"))
	}
	if !strings.Contains(recorder.Body.String(), `"code":"INGEST_PROTECTED"`) {
		t.Fatalf("body=%s", recorder.Body.String())
	}
}

func TestPlainTextMessageIngest(t *testing.T) {
	handler, db, token := newHTTPIngestHarness(t, 1000)

	query := url.Values{
		"title":          {"部署完成"},
		"route_key":      {"immediate"},
		"level":          {"warning"},
		"source":         {"ci-pipeline"},
		"content_format": {"markdown"},
	}
	req := httptest.NewRequest(http.MethodPost, "/messages?"+query.Encode(), strings.NewReader("**api-v1** 发布完成\n第二行日志"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("Idempotency-Key", "plain-text-1")
	req.Header.Set("X-Title", "ignored-header-title")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("query plain text status=%d body=%s", rec.Code, rec.Body.String())
	}

	var title, content, format, level, source, routeKey string
	if err := db.Read.QueryRow(`SELECT title,content,content_format,level,source,route_key FROM messages`).Scan(&title, &content, &format, &level, &source, &routeKey); err != nil {
		t.Fatal(err)
	}
	if title != "部署完成" || content != "**api-v1** 发布完成\n第二行日志" || format != "markdown" || level != "warning" || source != "ci-pipeline" || routeKey != "immediate" {
		t.Fatalf("persisted title=%q content=%q format=%q level=%q source=%q routeKey=%q", title, content, format, level, source, routeKey)
	}

	// Header fallback when query parameters are omitted
	headerReq := httptest.NewRequest(http.MethodPost, "/messages", strings.NewReader("disk usage 92%"))
	headerReq.Header.Set("Authorization", "Bearer "+token)
	headerReq.Header.Set("Content-Type", "text/plain")
	headerReq.Header.Set("X-Title", "Disk Alert")
	headerReq.Header.Set("X-Route-Key", "immediate")
	headerReq.Header.Set("X-Level", "error")
	headerReq.Header.Set("X-Source", "node-exporter")
	headerReq.Header.Set("X-Content-Format", "text")
	headerRec := httptest.NewRecorder()
	handler.ServeHTTP(headerRec, headerReq)
	if headerRec.Code != http.StatusAccepted {
		t.Fatalf("header plain text status=%d body=%s", headerRec.Code, headerRec.Body.String())
	}
	if err := db.Read.QueryRow(`SELECT title,content,content_format,level,source,route_key FROM messages ORDER BY rowid DESC LIMIT 1`).Scan(&title, &content, &format, &level, &source, &routeKey); err != nil {
		t.Fatal(err)
	}
	if title != "Disk Alert" || content != "disk usage 92%" || format != "text" || level != "error" || source != "node-exporter" || routeKey != "immediate" {
		t.Fatalf("header persisted title=%q content=%q format=%q level=%q source=%q routeKey=%q", title, content, format, level, source, routeKey)
	}
}

func TestPlainTextMessageValidationAndErrors(t *testing.T) {
	handler, _, token := newHTTPIngestHarness(t, 1000)
	tests := []struct {
		name        string
		path        string
		contentType string
		body        string
		wantStatus  int
		wantCode    string
	}{
		{name: "empty body", path: "/messages?route_key=immediate", contentType: "text/plain", body: "", wantStatus: http.StatusUnprocessableEntity, wantCode: "VALIDATION_FAILED"},
		{name: "unknown query param", path: "/messages?foo=bar", contentType: "text/plain", body: "hello", wantStatus: http.StatusBadRequest, wantCode: "INVALID_QUERY"},
		{name: "duplicate query param", path: "/messages?title=a&title=b", contentType: "text/plain", body: "hello", wantStatus: http.StatusBadRequest, wantCode: "INVALID_QUERY"},
		{name: "invalid level", path: "/messages?level=fatal&route_key=immediate", contentType: "text/plain", body: "hello", wantStatus: http.StatusUnprocessableEntity, wantCode: "VALIDATION_FAILED"},
		{name: "invalid content_format", path: "/messages?content_format=html&route_key=immediate", contentType: "text/plain", body: "hello", wantStatus: http.StatusUnprocessableEntity, wantCode: "VALIDATION_FAILED"},
		{name: "unsupported media type", path: "/messages", contentType: "application/xml", body: "<msg/>", wantStatus: http.StatusUnsupportedMediaType, wantCode: "UNSUPPORTED_MEDIA_TYPE"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", test.contentType)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != test.wantStatus || !strings.Contains(rec.Body.String(), `"code":"`+test.wantCode+`"`) {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

type httpEmptyLoader struct{}

func (httpEmptyLoader) LoadEnabled(context.Context) ([]routing.Rule, error) { return nil, nil }

type httpBlockingStore struct {
	started, release chan struct{}
	once             sync.Once
}

func (s *httpBlockingStore) DirectTargets(context.Context, []string) ([]routing.Target, error) {
	return nil, nil
}
func (s *httpBlockingStore) Persist(_ context.Context, commands []ingest.PreparedCommand) []ingest.Result {
	s.once.Do(func() { close(s.started) })
	<-s.release
	results := make([]ingest.Result, len(commands))
	for index, command := range commands {
		message := command.Messages[0]
		results[index].Messages = []ingest.MessageResult{{MessageID: message.ID, Status: message.Status}}
	}
	return results
}
func (s *httpBlockingStore) Status(context.Context, string, string) (ingest.MessageStatus, error) {
	return ingest.MessageStatus{}, nil
}
func (s *httpBlockingStore) Protected(context.Context, bool) error { return nil }
