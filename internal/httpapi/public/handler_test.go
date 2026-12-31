package public

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/httpapi/middleware"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/testdb"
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
			var title, content, routeKey, tokenName, ip string
			if err := db.Read.QueryRow(`SELECT title,content,route_key,token_name_snapshot,caller_ip FROM messages`).Scan(&title, &content, &routeKey, &tokenName, &ip); err != nil {
				t.Fatal(err)
			}
			if tokenName != "public" || ip != "192.0.2.1" {
				t.Fatalf("token=%q ip=%q", tokenName, ip)
			}
			if title != "部署完成" || content != "服务已恢复" || routeKey != "immediate" {
				t.Fatalf("persisted title=%q content=%q route_key=%q", title, content, routeKey)
			}
		})
	}
}

func TestSimplePushUsesTokenDefaultRoute(t *testing.T) {
	api, db, token := newIngestAPI(t, 1000)
	handler := api.Routes()
	updatePublicToken(t, api, func(item *auth.APIToken) { item.DefaultRouteKey = "immediate" })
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
	api, _, token := newIngestAPI(t, 1000)
	handler := api.Routes()
	updatePublicToken(t, api, func(item *auth.APIToken) {
		item.Scopes = []string{"messages:read:self"}
		item.AllowedChannelIDs = nil
	})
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
	if err = db.Read.QueryRow(`SELECT count(*) FROM messages WHERE token_name_snapshot='public' AND caller_ip='192.0.2.1'`).Scan(&count); err != nil || count != 500 {
		t.Fatalf("message count=%d err=%v", count, err)
	}
}

func newHTTPIngestHarness(t *testing.T, burst int) (http.Handler, *storage.Database, string) {
	t.Helper()
	api, db, token := newIngestAPI(t, burst)
	return api.Routes(), db, token
}

func newIngestAPI(t testing.TB, burst int, budget ...*operations.IngestBudget) (*Handler, *storage.Database, string) {
	t.Helper()
	ctx := context.Background()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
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
	writer := ingest.NewWriter(storage.IngestStore{DB: db}, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), ingest.QueueCapacity, budget...)
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := writer.Close(closeCtx); err != nil {
			t.Errorf("close writer: %v", err)
		}
	})
	timeSource := &clock.Fixed{Time: now}
	authService, err := auth.NewService(t.Context(), storage.AuthStore{DB: db}, timeSource, ids.NewULIDGenerator())
	if err != nil {
		t.Fatal(err)
	}
	return New(authService, writer, timeSource), db, token
}

func updatePublicToken(t *testing.T, api *Handler, edit func(*auth.APIToken)) {
	t.Helper()
	items, err := api.auth.ListAPITokens(t.Context())
	if err != nil || len(items) != 1 {
		t.Fatalf("tokens=%d err=%v", len(items), err)
	}
	edit(&items[0])
	if err := api.auth.UpdateAPIToken(t.Context(), auth.Session{}, items[0], auth.Client{}); err != nil {
		t.Fatal(err)
	}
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
	authService, err := auth.NewService(t.Context(), storage.AuthStore{DB: db}, clock.System{}, ids.NewULIDGenerator())
	if err != nil {
		t.Fatal(err)
	}
	handler := New(authService, writer, clock.System{}).Routes()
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
		{name: "also_apply_routes rejected in plain text", path: "/messages?also_apply_routes=true", contentType: "text/plain", body: "hello", wantStatus: http.StatusBadRequest, wantCode: "INVALID_QUERY"},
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

func TestJSONEmptyContentAndIdempotencyKeyConflict(t *testing.T) {
	handler, _, token := newHTTPIngestHarness(t, 1000)

	empty := performPublicRequest(handler, token, "/messages", []byte(`{"title":"only title"}`), "")
	if empty.Code != http.StatusUnprocessableEntity || !strings.Contains(empty.Body.String(), `"code":"VALIDATION_FAILED"`) {
		t.Fatalf("empty content status=%d body=%s", empty.Code, empty.Body.String())
	}

	mismatch := performPublicRequest(handler, token, "/messages", []byte(`{"content":"body","idempotency_key":"body-key"}`), "header-key")
	if mismatch.Code != http.StatusBadRequest || !strings.Contains(mismatch.Body.String(), `"code":"INVALID_PARAMS"`) {
		t.Fatalf("idempotency mismatch status=%d body=%s", mismatch.Code, mismatch.Body.String())
	}

	matched := performPublicRequest(handler, token, "/messages", []byte(`{"content":"body","route_key":"immediate","idempotency_key":"same-key"}`), "same-key")
	if matched.Code != http.StatusAccepted {
		t.Fatalf("matched idempotency status=%d body=%s", matched.Code, matched.Body.String())
	}
	if !strings.HasPrefix(matched.Header().Get("Location"), "/api/v1/messages/") {
		t.Fatalf("missing Location header: %q", matched.Header().Get("Location"))
	}
	if matched.Header().Get("X-RateLimit-Limit") != "1000" || matched.Header().Get("X-RateLimit-Remaining") == "" {
		t.Fatalf("missing rate limit headers: limit=%q remaining=%q", matched.Header().Get("X-RateLimit-Limit"), matched.Header().Get("X-RateLimit-Remaining"))
	}
}

func TestAlsoApplyRoutesInJSONBodyAndConflictCheck(t *testing.T) {
	handler, _, token := newHTTPIngestHarness(t, 1000)

	conflict := performPublicRequest(handler, token, "/messages?also_apply_routes=false", []byte(`{"content":"body","route_key":"immediate","channel_ids":["channel"],"also_apply_routes":true}`), "")
	if conflict.Code != http.StatusBadRequest || !strings.Contains(conflict.Body.String(), `"code":"INVALID_PARAMS"`) {
		t.Fatalf("also_apply_routes conflict status=%d body=%s", conflict.Code, conflict.Body.String())
	}

	bodyTrue := performPublicRequest(handler, token, "/messages", []byte(`{"content":"body","route_key":"immediate","channel_ids":["channel"],"also_apply_routes":true}`), "body-also-key")
	if bodyTrue.Code != http.StatusAccepted {
		t.Fatalf("body also_apply_routes status=%d body=%s", bodyTrue.Code, bodyTrue.Body.String())
	}
	// Retrying with query param instead of body field must produce the same idempotency hash.
	queryTrue := performPublicRequest(handler, token, "/messages?also_apply_routes=true", []byte(`{"content":"body","route_key":"immediate","channel_ids":["channel"]}`), "body-also-key")
	if queryTrue.Code != http.StatusAccepted || !strings.Contains(queryTrue.Body.String(), `"deduplicated":true`) {
		t.Fatalf("query retry deduplication failed: status=%d body=%s", queryTrue.Code, queryTrue.Body.String())
	}
}

func TestBatchRejectsUnsupportedMediaTypeAndBurstExceeded(t *testing.T) {
	handler, _, token := newHTTPIngestHarness(t, 2)

	wrongCT := httptest.NewRequest(http.MethodPost, "/messages/batch", strings.NewReader(`{"atomic":true,"messages":[{"content":"a"}]}`))
	wrongCT.Header.Set("Authorization", "Bearer "+token)
	wrongCT.Header.Set("Content-Type", "text/plain")
	wrongRec := httptest.NewRecorder()
	handler.ServeHTTP(wrongRec, wrongCT)
	if wrongRec.Code != http.StatusUnsupportedMediaType || !strings.Contains(wrongRec.Body.String(), `"code":"UNSUPPORTED_MEDIA_TYPE"`) {
		t.Fatalf("wrong content type status=%d body=%s", wrongRec.Code, wrongRec.Body.String())
	}

	burstBody := []byte(`{"atomic":true,"messages":[{"content":"1","route_key":"immediate"},{"content":"2","route_key":"immediate"},{"content":"3","route_key":"immediate"}]}`)
	burstRec := performPublicRequest(handler, token, "/messages/batch", burstBody, "")
	if burstRec.Code != http.StatusTooManyRequests || !strings.Contains(burstRec.Body.String(), `"burst_exceeded"`) || burstRec.Header().Get("Retry-After") != "" {
		t.Fatalf("burst exceeded status=%d retry-after=%q body=%s", burstRec.Code, burstRec.Header().Get("Retry-After"), burstRec.Body.String())
	}
}

func TestRateLimitDynamicRetryAfter(t *testing.T) {
	api, _, token := newIngestAPI(t, 1)
	handler := api.Routes()
	updatePublicToken(t, api, func(item *auth.APIToken) { item.RatePerSecond = 0.2 })
	first := performPublicRequest(handler, token, "/messages", []byte(`{"content":"one","route_key":"immediate"}`), "")
	if first.Code != http.StatusAccepted {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body.String())
	}
	second := performPublicRequest(handler, token, "/messages", []byte(`{"content":"two","route_key":"immediate"}`), "")
	if second.Code != http.StatusTooManyRequests || second.Header().Get("Retry-After") != "5" {
		t.Fatalf("second status=%d retry-after=%q body=%s", second.Code, second.Header().Get("Retry-After"), second.Body.String())
	}
}

func TestMessageStatusDeliverySummaryAndDBErrorMapping(t *testing.T) {
	handler, _, token := newHTTPIngestHarness(t, 1000)

	created := performPublicRequest(handler, token, "/messages", []byte(`{"content":"status check","route_key":"immediate"}`), "")
	if created.Code != http.StatusAccepted {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var accepted struct {
		Data struct {
			MessageID string `json:"message_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/messages/"+accepted.Data.MessageID, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status endpoint code=%d body=%s", rec.Code, rec.Body.String())
	}
	var statusResp struct {
		Data ingest.MessageStatus `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &statusResp); err != nil {
		t.Fatal(err)
	}
	if statusResp.Data.DeliveryCount != 1 || statusResp.Data.DeliverySummary.Pending != 1 {
		t.Fatalf("unexpected delivery summary: %+v", statusResp.Data)
	}

	notFoundReq := httptest.NewRequest(http.MethodGet, "/messages/does-not-exist", nil)
	notFoundReq.Header.Set("Authorization", "Bearer "+token)
	notFoundRec := httptest.NewRecorder()
	handler.ServeHTTP(notFoundRec, notFoundReq)
	if notFoundRec.Code != http.StatusNotFound || !strings.Contains(notFoundRec.Body.String(), `"code":"NOT_FOUND"`) {
		t.Fatalf("not found code=%d body=%s", notFoundRec.Code, notFoundRec.Body.String())
	}

	// Non-NotFound store errors must surface as 500 rather than 404.
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	errToken := "nr_live_status-err-test"
	hash := sha256.Sum256([]byte(errToken))
	now := time.Now().UnixMilli()
	if _, err = db.Write.Exec(`INSERT INTO api_tokens(id,name,token_prefix,token_hash,scopes_json,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('token','err','prefix',?,'["messages:read:self"]',100,100,?,?)`, hash[:], now, now); err != nil {
		t.Fatal(err)
	}
	registry := routing.NewRegistry(httpEmptyLoader{})
	_ = registry.Reload(ctx)
	writer := ingest.NewWriter(httpErrorStatusStore{err: errors.New("sqlite io error")}, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.System{}, ids.NewULIDGenerator(), 8)
	defer writer.Close(ctx)
	authService, err := auth.NewService(t.Context(), storage.AuthStore{DB: db}, clock.System{}, ids.NewULIDGenerator())
	if err != nil {
		t.Fatal(err)
	}
	errHandler := New(authService, writer, clock.System{}).Routes()

	errReq := httptest.NewRequest(http.MethodGet, "/messages/any", nil)
	errReq.Header.Set("Authorization", "Bearer "+errToken)
	errRec := httptest.NewRecorder()
	errHandler.ServeHTTP(errRec, errReq)
	if errRec.Code != http.StatusInternalServerError || !strings.Contains(errRec.Body.String(), `"code":"INTERNAL_ERROR"`) {
		t.Fatalf("store error status=%d body=%s", errRec.Code, errRec.Body.String())
	}
}

func TestInvalidAPITokenIPRateLimit(t *testing.T) {
	handler, _, _ := newHTTPIngestHarness(t, 1000)
	for range 60 {
		req := httptest.NewRequest(http.MethodPost, "/messages", strings.NewReader(`{"content":"hi"}`))
		req.RemoteAddr = "198.51.100.20:4321"
		req.Header.Set("Authorization", "Bearer nr_live_wrong_token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 before limit, got %d body=%s", rec.Code, rec.Body.String())
		}
	}
	blocked := httptest.NewRequest(http.MethodPost, "/messages", strings.NewReader(`{"content":"hi"}`))
	blocked.RemoteAddr = "198.51.100.20:4321"
	blocked.Header.Set("Authorization", "Bearer nr_live_wrong_token")
	blocked.Header.Set("Content-Type", "application/json")
	blockedRec := httptest.NewRecorder()
	handler.ServeHTTP(blockedRec, blocked)
	if blockedRec.Code != http.StatusTooManyRequests || blockedRec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 after 60 invalid auth attempts, got %d retry-after=%q body=%s", blockedRec.Code, blockedRec.Header().Get("Retry-After"), blockedRec.Body.String())
	}
}

type httpErrorStatusStore struct{ err error }

func (httpErrorStatusStore) DirectShortIDs(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (httpErrorStatusStore) DirectTargets(context.Context, []string) ([]routing.Target, error) {
	return nil, nil
}
func (httpErrorStatusStore) Persist(context.Context, []ingest.PreparedCommand) []ingest.Result {
	return nil
}
func (s httpErrorStatusStore) Status(context.Context, string, string) (ingest.MessageStatus, error) {
	return ingest.MessageStatus{}, s.err
}

type httpEmptyLoader struct{}

func (httpEmptyLoader) LoadEnabled(context.Context) ([]routing.Rule, error) { return nil, nil }

type httpBlockingStore struct {
	started, release chan struct{}
	once             sync.Once
}

func (s *httpBlockingStore) DirectShortIDs(context.Context, []string) (map[string]string, error) {
	return nil, nil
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

func TestMessageCallerSnapshotSurvivesReplayAndTokenRemoval(t *testing.T) {
	api, db, token := newIngestAPI(t, 1000)
	handler := middleware.Security()(api.Routes())
	send := func(ip string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/messages", strings.NewReader(`{"content":"deploy","route_key":"immediate"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "deploy-1")
		req.Header.Set("X-Forwarded-For", ip)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
	send("2001:db8::42")
	updatePublicToken(t, api, func(item *auth.APIToken) { item.Name = "renamed" })
	send("192.0.2.9")
	if _, err := api.auth.RevokeAPIToken(t.Context(), auth.Session{}, "token", auth.Client{}); err != nil {
		t.Fatal(err)
	}
	api.clock.(*clock.Fixed).Time = api.clock.Now().Add(auth.RevokedTokenDeleteDelay)
	if err := api.auth.DeleteAPIToken(t.Context(), auth.Session{}, "token", auth.Client{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store := storage.ManagementStore{DB: db}
	page, err := store.Messages(ctx, management.ListOptions{Limit: 10, Query: "deploy"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("messages=%d err=%v", len(page.Items), err)
	}
	item := page.Items[0]
	detail, err := store.Message(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range []management.Message{item, detail} {
		if msg.TokenName != "public" || msg.CallerIP != "2001:db8::42" {
			t.Fatalf("token=%q ip=%q", msg.TokenName, msg.CallerIP)
		}
	}
}

func TestDirectShortIDsAndRouteTargets(t *testing.T) {
	api, db, token := newIngestAPI(t, 1000)
	handler := api.Routes()
	if _, err := db.Write.Exec(`
		INSERT INTO channels(id,name,provider_type,enabled,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('phone-id','手机','fake',1,10,10,1,1);
		INSERT INTO channel_short_ids VALUES ('My-phone','phone-id',1), ('old','phone-id',0), ('group','channel',1)`); err != nil {
		t.Fatal(err)
	}
	updatePublicToken(t, api, func(item *auth.APIToken) {
		item.Scopes = []string{"messages:send", "messages:send:direct"}
		item.AllowedChannelIDs = []string{"phone-id"}
	})
	if err := (storage.TemplateStore{DB: db}).Seed(t.Context(), templates.DefaultTemplates(time.Now())); err != nil {
		t.Fatal(err)
	}
	send := func(ids, key string, also bool, status int, want string) {
		t.Helper()
		body := fmt.Sprintf(`{"content":"hello","route_key":"immediate","channel_ids":%s,"also_apply_routes":%t}`, ids, also)
		got := performPublicRequest(handler, token, "/messages", []byte(body), key)
		if got.Code != status || !strings.Contains(got.Body.String(), want) {
			t.Fatalf("ids=%s also=%t: %d %s, want %d %q", ids, also, got.Code, got.Body.String(), status, want)
		}
	}
	send(`["My-phone","phone-id"]`, "same", false, 202, `"delivery_count":1`)
	send(`["phone-id"]`, "same", false, 202, `"deduplicated":true`)
	for _, id := range []string{"手机", "my-phone", "old", "unknown", "group", "channel"} {
		send(fmt.Sprintf("[%q]", id), "", false, 403, "Use the short ID or system ID from Channels instead of the channel name")
	}
	send(`["My-phone"]`, "", true, 403, "messages:send:routes-and-direct")
	batch := performPublicRequest(handler, token, "/messages/batch", []byte(`{"atomic":true,"messages":[{"content":"ok","channel_ids":["My-phone"]},{"content":"bad","channel_ids":["group"]}]}`), "")
	if batch.Code != 403 {
		t.Fatalf("batch: %s", batch.Body.String())
	}
	var count int
	if err := db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("messages=%d err=%v", count, err)
	}
	updatePublicToken(t, api, func(item *auth.APIToken) {
		item.Scopes = append(item.Scopes, "messages:send:routes-and-direct")
	})
	// 群由路由选中，无需加入直发列表。两条路径都应继续使用原有的 Fake 自定义模板。
	send(`["My-phone"]`, "", true, 202, `"delivery_count":2`)
	send(`[]`, "", false, 202, `"delivery_count":1`)
	if err := db.Read.QueryRow(`SELECT count(*) FROM deliveries WHERE template_id='template' AND channel_id='channel'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("route deliveries=%d err=%v", count, err)
	}
	updatePublicToken(t, api, func(item *auth.APIToken) { item.AllowedChannelIDs = []string{"channel"} })
	send(`["phone-id"]`, "", false, 403, "DIRECT_CHANNEL_DENIED")
	send(`["group"]`, "", true, 202, `"delivery_count":1`)
	// 同一通道绑定不同模板时分别投递。
	if _, err := db.Write.Exec(`INSERT INTO message_templates(id,name,provider_type,format,body_template,created_at_ms,updated_at_ms)
		VALUES('earlier','Earlier','fake','text','{{ .Content }}',1,1)`); err != nil {
		t.Fatal(err)
	}
	send(`["group"]`, "", true, 202, `"delivery_count":2`)
	if _, err := db.Write.Exec(`UPDATE message_templates SET enabled=0 WHERE id IN ('template','earlier')`); err != nil {
		t.Fatal(err)
	}
	send(`["group"]`, "", false, 202, `"delivery_count":1`)
	if err := db.Read.QueryRow(`SELECT count(*) FROM deliveries WHERE template_id='builtin.fake.text'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("fallback deliveries=%d err=%v", count, err)
	}
}

func TestDirectConfigurationErrors(t *testing.T) {
	api, db, token := newIngestAPI(t, 1000)
	handler := api.Routes()
	for _, tc := range []struct {
		sql    string
		status int
		want   string
	}{
		{`UPDATE message_templates SET enabled=0`, 422, "DIRECT_TEMPLATE_UNAVAILABLE"},
		{`UPDATE channels SET enabled=0`, 409, "CHANNEL_DISABLED"},
		{`UPDATE channels SET archived_at_ms=1`, 409, "CHANNEL_ARCHIVED"},
	} {
		if _, err := db.Write.Exec(tc.sql); err != nil {
			t.Fatal(err)
		}
		got := performPublicRequest(handler, token, "/messages", []byte(`{"content":"body","channel_ids":["channel"]}`), "")
		if got.Code != tc.status || !strings.Contains(got.Body.String(), tc.want) {
			t.Fatalf("%s: got %d %s, want %d %s", tc.sql, got.Code, got.Body.String(), tc.status, tc.want)
		}
	}
	updatePublicToken(t, api, func(item *auth.APIToken) {
		item.Scopes = []string{"messages:send"}
		item.AllowedChannelIDs = nil
	})
	got := performPublicRequest(handler, token, "/messages", []byte(`{"content":"body","channel_ids":["channel"]}`), "")
	if got.Code != 403 || !strings.Contains(got.Body.String(), `"required_scope":"messages:send:direct"`) {
		t.Fatalf("missing direct scope: %d %s", got.Code, got.Body.String())
	}
}

func TestIngestMemoryLimitAndRecovery(t *testing.T) {
	budget := operations.NewIngestBudget(16, 0)
	api, db, token := newIngestAPI(t, 1000, budget)
	handler := api.RoutesV2()
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/messages/batch", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.ContentLength = -1
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	// 分别在解码及逐条渲染过程中耗尽预算。原子批量不能留下部分消息。
	item := `{"route_key":"immediate","content":"` + strings.Repeat("a", 64<<10) + `"}`
	for _, n := range []int{96, 64} {
		res := post(`{"messages":[` + strings.Repeat(item+",", n-1) + item + `]}`)
		if res.Code != 413 || !strings.Contains(res.Body.String(), "INGEST_MEMORY_LIMIT_EXCEEDED") || budget.Snapshot().UsedBytes != 0 {
			t.Fatalf("n=%d status=%d %s budget=%+v", n, res.Code, res.Body, budget.Snapshot())
		}
	}
	var count int
	if err := db.Read.QueryRow("SELECT count(*) FROM messages").Scan(&count); err != nil || count != 0 {
		t.Fatalf("partially committed: %d %v", count, err)
	}
	if res := post(`{"messages":[{"content":"ok"}]}`); res.Code != 202 || budget.Snapshot().UsedBytes != 0 {
		t.Fatal(res.Code, res.Body, budget.Snapshot())
	}
}

func TestIngestBudgetHeldAfterHTTPDisconnect(t *testing.T) {
	api, _, token := newIngestAPI(t, 1000)
	budget := operations.NewIngestBudget(16, 0)
	store := &httpBlockingStore{started: make(chan struct{}), release: make(chan struct{})}
	writer := ingest.NewWriter(store, routing.NewRegistry(httpEmptyLoader{}), templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.System{}, ids.NewULIDGenerator(), 1, budget)
	handler := New(api.auth, writer, clock.System{}).Routes()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/messages", strings.NewReader(`{"content":"test"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	returned := make(chan struct{})
	go func() { handler.ServeHTTP(httptest.NewRecorder(), req); close(returned) }()
	<-store.started
	cancel()
	<-returned
	state := budget.Snapshot()
	if state.UsedBytes == 0 || !budget.TryReserve(state.BudgetBytes-state.UsedBytes, state.BudgetBytes) {
		t.Error(state)
	}
	other := performPublicRequest(handler, token, "/messages", []byte(`{"content":"retry"}`), "")
	if other.Code != 503 || other.Header().Get("Retry-After") != "1" || !strings.Contains(other.Body.String(), "QUEUE_INGEST_OVERLOADED") {
		t.Error(other.Code, other.Body)
	}
	budget.Release(state.BudgetBytes - state.UsedBytes)
	close(store.release)
	if err := writer.Close(t.Context()); err != nil || budget.Snapshot().UsedBytes != 0 {
		t.Fatal(err, budget.Snapshot())
	}
}

func TestIngestRejectedUpload(t *testing.T) {
	budget := operations.NewIngestBudget(16, 0)
	api, _, token := newIngestAPI(t, 1000, budget)
	server := httptest.NewServer(middleware.APIBodyLimit(http.StripPrefix("/api/v2", api.RoutesV2())))
	defer server.Close()
	limit := budget.Snapshot().BudgetBytes
	if !budget.TryReserve(limit, limit) {
		t.Fatal("reserve ingest budget")
	}
	defer budget.Release(limit)

	// 用真实 HTTP/1 连接检查首个响应。等待 100 的客户端和中途停传的客户端都不再发送正文。
	const size = 512 << 10
	for _, mode := range []string{"direct", "expect", "stalled"} {
		t.Run(mode, func(t *testing.T) {
			conn, err := net.DialTimeout("tcp", server.Listener.Addr().String(), 3*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			extra, body := "", ""
			switch mode {
			case "direct":
				body = strings.Repeat("a", size)
			case "expect":
				extra = "Expect: 100-continue\r\n"
			case "stalled":
				body = "{"
			}
			if _, err := fmt.Fprintf(conn, "POST /api/v2/messages/batch HTTP/1.1\r\nHost: localhost\r\nAuthorization: Bearer %s\r\nContent-Length: %d\r\n%s\r\n%s", token, size, extra, body); err != nil {
				t.Fatal(err)
			}
			res, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != 503 || res.Header.Get("Retry-After") != "1" || res.Close != (mode != "direct") {
				t.Fatalf("status=%d headers=%v close=%t", res.StatusCode, res.Header, res.Close)
			}
		})
	}
}

// 每轮 32 个 1.5 MiB 的并发请求，随后用同一令牌验证小请求立即恢复。
func BenchmarkHTTPOverload(b *testing.B) {
	b.Run("Expect", func(b *testing.B) { benchmarkOverload(b, true) })
	b.Run("Direct", func(b *testing.B) { benchmarkOverload(b, false) })
}

func benchmarkOverload(b *testing.B, expect bool) {
	budget := operations.NewIngestBudget(0, 0)
	api, db, token := newIngestAPI(b, 1000000, budget)
	server := httptest.NewServer(middleware.APIBodyLimit(http.StripPrefix("/api/v2", api.RoutesV2())))
	defer server.Close()
	client := server.Client()
	client.Timeout = 20 * time.Second
	ctx := b.Context()
	var continued atomic.Int64
	if expect {
		// httptest 的 Transport 默认不等待 100。在发送正文前留出一次握手机会，
		// 并计数实际收到的中间响应，避免两个场景都变成直接发送。
		client.Transport.(*http.Transport).ExpectContinueTimeout = time.Second
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{Got100Continue: func() { continued.Add(1) }})
	}
	item := `{"route_key":"immediate","content":"` + strings.Repeat("a", 64<<10) + `"}`
	payload := `{"messages":[` + strings.Repeat(item+",", 23) + item + `]}`
	post := func(body string) int {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/v2/messages/batch", strings.NewReader(body))
		if err != nil {
			b.Error(err)
			return 0
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		if expect {
			req.Header.Set("Expect", "100-continue")
		}
		res, err := client.Do(req)
		if err != nil {
			b.Error(err)
			return 0
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode == 503 && (res.Header.Get("Retry-After") != "1" || !bytes.Contains(data, []byte("QUEUE_INGEST_OVERLOADED"))) {
			b.Error(err, res.StatusCode, string(data))
		}
		return res.StatusCode
	}
	var accepted, busy int
	b.ResetTimer()
	for range b.N {
		codes := make(chan int, 32)
		for range cap(codes) {
			go func() { codes <- post(payload) }()
		}
		for range cap(codes) {
			switch code := <-codes; code {
			case 202:
				accepted++
			case 503:
				busy++
			default:
				b.Errorf("unexpected status %d", code)
			}
		}
		if budget.Snapshot().UsedBytes != 0 || post(`{"messages":[{"content":"ok"}]}`) != 202 {
			b.Fatal("failed to recover", budget.Snapshot())
		}
	}
	b.StopTimer()
	var count int
	if err := db.Read.QueryRow("SELECT count(*) FROM messages").Scan(&count); err != nil || count != 24*accepted+b.N {
		b.Fatal(count, accepted, err)
	}
	if expect && continued.Load() < int64(accepted+b.N) {
		b.Fatalf("received %d 100 Continue responses for %d accepted requests", continued.Load(), accepted+b.N)
	}
	b.ReportMetric(float64(continued.Load()), "continues")
	b.ReportMetric(float64(accepted)/float64(b.N), "accepted/round")
	b.ReportMetric(float64(busy)/float64(b.N), "busy/round")
	b.ReportMetric(float64(budget.Snapshot().BudgetBytes), "budget-B")
	b.ReportMetric(float64(budget.Snapshot().CgroupBytes), "cgroup-B")
}
