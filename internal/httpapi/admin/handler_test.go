package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	appmiddleware "github.com/luoye663/NotifyRelay/internal/httpapi/middleware"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/update"
)

type sequenceGenerator struct {
	mu   sync.Mutex
	next int
}

func (g *sequenceGenerator) New() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.next++
	return fmt.Sprintf("request-%03d", g.next), nil
}
func testHandler(t *testing.T, config Config) http.Handler {
	t.Helper()
	return testHandlerWithPush(t, config, false)
}
func testHandlerWithPush(t *testing.T, config Config, enabled bool) http.Handler {
	t.Helper()
	database, err := storage.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	generator := &sequenceGenerator{}
	service, err := auth.NewService(t.Context(), storage.AuthStore{DB: database}, clock.Fixed{Time: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}, generator)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	registry := builtin.MustRegistry()
	channelService := channels.NewService(storage.ChannelStore{DB: database}, registry, manager, clock.Fixed{Time: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}, generator)
	templateService := templates.NewService(storage.TemplateStore{DB: database}, registry, templates.NewEngine(time.UTC), clock.Fixed{Time: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}, generator)
	if err := templateService.Seed(context.Background()); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	routeStore := storage.RouteStore{DB: database}
	routeRegistry := routing.NewRegistry(routeStore)
	if err := routeRegistry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	routeService := routing.NewService(routeStore, routeRegistry, clock.Fixed{Time: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}, generator)
	managementService := management.New(storage.ManagementStore{DB: database, Secrets: manager}, clock.Fixed{Time: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)})
	service.SetTokenRevealTTL(func(ctx context.Context) time.Duration {
		settings, err := managementService.Settings(ctx)
		if err != nil || settings.TokenRevealTTLSeconds <= 0 {
			return auth.DefaultTokenRevealTTL
		}
		return time.Duration(settings.TokenRevealTTLSeconds) * time.Second
	})
	devices := push.New(database, manager, push.Options{Bind: "127.0.0.1:0", MaxConnections: 4}, observability.NewMetrics().Registry, logger)
	if enabled {
		start, err := devices.Prepare(true, "push.example.org:26549")
		if err != nil {
			t.Fatal(err)
		}
		start(true)
		t.Cleanup(devices.Close)
	}
	return appmiddleware.Security()(appmiddleware.RequestID(generator, logger)(New(service, channelService, registry, templateService, config, Dependencies{Updates: update.New(t.TempDir()), Routes: routeService, Management: managementService, Push: devices}).Routes()))
}
func request(handler http.Handler, method, path, body, remoteAddr string, headers map[string]string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, "http://notifyrelay.test"+path, bytes.NewBufferString(body))
	req.Host = "notifyrelay.test"
	req.RemoteAddr = remoteAddr
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	handler.ServeHTTP(recorder, req)
	return recorder
}

func TestNonLoopbackSetupTokenCookieAndCSRF(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: false, SetupToken: "one-time-setup-token"})
	denied := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery","setupToken":"wrong"}`, "192.0.2.5:1234", nil)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("wrong setup token status = %d", denied.Code)
	}
	created := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery","setupToken":"one-time-setup-token"}`, "192.0.2.5:1234", nil)
	if created.Code != http.StatusCreated {
		t.Fatalf("setup status = %d body=%s", created.Code, created.Body.String())
	}
	cookie := created.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("unsafe session cookie: %+v", cookie)
	}
	var envelope struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	withoutCSRF := request(handler, http.MethodPost, "/auth/logout", "{}", "192.0.2.5:1234", map[string]string{"Cookie": cookie.String()})
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status = %d", withoutCSRF.Code)
	}
	loggedOut := request(handler, http.MethodPost, "/auth/logout", "{}", "192.0.2.5:1234", map[string]string{"Cookie": cookie.String(), "X-CSRF-Token": envelope.Data.CSRF})
	if loggedOut.Code != http.StatusOK {
		t.Fatalf("logout status = %d body=%s", loggedOut.Code, loggedOut.Body.String())
	}
	if loggedOut.Header().Get("X-Request-ID") == "" || !strings.Contains(loggedOut.Body.String(), "request_id") {
		t.Fatal("response omitted request ID")
	}
}

func TestLoopbackAndOriginSetupRules(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	remote := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "192.0.2.5:1234", nil)
	if remote.Code != http.StatusForbidden {
		t.Fatalf("remote setup status = %d", remote.Code)
	}
	origin := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", map[string]string{"Origin": "https://evil.example"})
	if origin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin setup status = %d", origin.Code)
	}
	created := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", map[string]string{"Origin": "http://notifyrelay.test"})
	if created.Code != http.StatusCreated {
		t.Fatalf("loopback setup status = %d: %s", created.Code, created.Body.String())
	}
	again := request(handler, http.MethodPost, "/setup", `{"username":"admin2","password":"another good password"}`, "127.0.0.1:1234", nil)
	if again.Code != http.StatusConflict {
		t.Fatalf("repeat setup status = %d", again.Code)
	}
}

func TestSecureCookieUsesForwardedHTTPS(t *testing.T) {
	handler := testHandlerWithSecurity(t, Config{BindLoopback: false, SetupToken: "setup-token"})
	created := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery","setupToken":"setup-token"}`, "127.0.0.1:1234", map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-For": "192.0.2.8"})
	if created.Code != http.StatusCreated {
		t.Fatalf("proxied setup status = %d: %s", created.Code, created.Body.String())
	}
	for _, cookie := range created.Result().Cookies() {
		if !cookie.Secure {
			t.Fatalf("cookie %s is not Secure behind trusted HTTPS proxy", cookie.Name)
		}
	}
}

func TestForwardedHTTPSOriginAndCookieSecurity(t *testing.T) {
	handler := testHandlerWithSecurity(t, Config{BindLoopback: false, SetupToken: "setup-token"})
	body := `{"username":"admin","password":"correct horse battery","setupToken":"setup-token"}`
	for _, test := range []struct {
		name, remote, proto, origin string
	}{
		{"HTTP with HTTPS origin", "192.0.2.1:1", "", "https://public.test"},
		{"HTTPS with HTTP origin", "192.0.2.1:1", "https", "http://public.test"},
		{"invalid forwarded proto", "192.0.2.1:1", "javascript", "https://public.test"},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := map[string]string{}
			if test.proto != "" {
				headers["X-Forwarded-Proto"] = test.proto
			}
			if test.origin != "" {
				headers["Origin"] = test.origin
			}
			response := requestHost(handler, http.MethodPost, "/setup", body, test.remote, "public.test", headers)
			if response.Code != http.StatusForbidden || len(response.Result().Cookies()) != 0 || len(response.Header().Values("Set-Cookie")) != 0 {
				t.Fatalf("status=%d cookies=%v headers=%v body=%s", response.Code, response.Result().Cookies(), response.Header().Values("Set-Cookie"), response.Body.String())
			}
		})
	}
	created := requestHost(handler, http.MethodPost, "/setup", body, "10.0.0.1:1", "public.test", map[string]string{"X-Forwarded-Proto": "https", "Origin": "https://public.test"})
	if created.Code != http.StatusCreated {
		t.Fatalf("trusted setup status=%d body=%s", created.Code, created.Body.String())
	}
	for _, cookie := range created.Result().Cookies() {
		if !cookie.Secure {
			t.Fatalf("trusted HTTPS cookie %s is not Secure", cookie.Name)
		}
	}
	var setupEnvelope struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &setupEnvelope); err != nil {
		t.Fatal(err)
	}
	var sessionCookie *http.Cookie
	for _, cookie := range created.Result().Cookies() {
		if cookie.Name == auth.SessionCookieName {
			sessionCookie = cookie
		}
	}
	if sessionCookie == nil {
		t.Fatal("trusted setup omitted session cookie")
	}
	logoutHeaders := map[string]string{"Cookie": sessionCookie.String(), "X-CSRF-Token": setupEnvelope.Data.CSRF, "Origin": "https://public.test"}
	logout := requestHost(handler, http.MethodPost, "/auth/logout", `{}`, "192.0.2.1:1", "public.test", logoutHeaders)
	if logout.Code != http.StatusForbidden || len(logout.Result().Cookies()) != 0 {
		t.Fatalf("downgraded mutation status=%d cookies=%v body=%s", logout.Code, logout.Result().Cookies(), logout.Body.String())
	}
	loginBody := `{"username":"admin","password":"correct horse battery"}`
	login := requestHost(handler, http.MethodPost, "/auth/login", loginBody, "192.0.2.1:1", "public.test", map[string]string{"Origin": "https://public.test"})
	if login.Code != http.StatusForbidden || len(login.Result().Cookies()) != 0 {
		t.Fatalf("downgraded login status=%d cookies=%v body=%s", login.Code, login.Result().Cookies(), login.Body.String())
	}
	login = requestHost(handler, http.MethodPost, "/auth/login", loginBody, "10.0.0.1:1", "public.test", map[string]string{"X-Forwarded-Proto": "https", "Origin": "https://public.test"})
	if login.Code != http.StatusOK {
		t.Fatalf("trusted login status=%d body=%s", login.Code, login.Body.String())
	}
}

func requestHost(handler http.Handler, method, path, body, remoteAddr, host string, headers map[string]string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, "http://"+host+path, bytes.NewBufferString(body))
	req.Host, req.RemoteAddr = host, remoteAddr
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	handler.ServeHTTP(recorder, req)
	return recorder
}

func testHandlerWithSecurity(t *testing.T, config Config) http.Handler {
	t.Helper()
	database, err := storage.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	generator := &sequenceGenerator{}
	timeSource := clock.Fixed{Time: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}
	service, err := auth.NewService(t.Context(), storage.AuthStore{DB: database}, timeSource, generator)
	if err != nil {
		t.Fatal(err)
	}
	manager, _ := secrets.NewManager(make([]byte, 32))
	registry := builtin.MustRegistry()
	channelService := channels.NewService(storage.ChannelStore{DB: database}, registry, manager, timeSource, generator)
	templateService := templates.NewService(storage.TemplateStore{DB: database}, registry, templates.NewEngine(time.UTC), timeSource, generator)
	if err := templateService.Seed(context.Background()); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	routeStore := storage.RouteStore{DB: database}
	routeRegistry := routing.NewRegistry(routeStore)
	if err := routeRegistry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	routeService := routing.NewService(routeStore, routeRegistry, timeSource, generator)
	return appmiddleware.Security()(appmiddleware.RequestID(generator, logger)(New(service, channelService, registry, templateService, config, Dependencies{Routes: routeService}).Routes()))
}

func TestDashboardTrendRanges(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	created := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", nil)
	if created.Code != http.StatusCreated {
		t.Fatal(created.Code)
	}
	headers := map[string]string{"Cookie": created.Result().Cookies()[0].String()}
	for _, tc := range []struct {
		query    string
		duration time.Duration
		count    int
	}{
		{"", 24 * time.Hour, 12},
		{"?range=1h", time.Hour, 12},
		{"?range=6h", 6 * time.Hour, 12},
		{"?range=7d", 7 * 24 * time.Hour, 14},
	} {
		res := request(handler, http.MethodGet, "/dashboard/trends"+tc.query, "", "127.0.0.1:1234", headers)
		var body struct {
			Data management.Trends `json:"data"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != http.StatusOK || len(body.Data.Buckets) != tc.count || body.Data.ToMS-body.Data.FromMS+1 != tc.duration.Milliseconds() {
			t.Fatalf("trends %s: %d %s", tc.query, res.Code, res.Body.String())
		}
	}
	for _, path := range []string{"/dashboard/trends?range=invalid", "/messages?origin=invalid"} {
		if res := request(handler, http.MethodGet, path, "", "127.0.0.1:1234", headers); res.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d", path, res.Code)
		}
	}
}

func TestProviderTypesRequireSession(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	unauthorized := request(handler, http.MethodGet, "/provider-types", "", "127.0.0.1:1234", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.Code)
	}
	created := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", nil)
	cookie := created.Result().Cookies()[0]
	listed := request(handler, http.MethodGet, "/provider-types", "", "127.0.0.1:1234", map[string]string{"Cookie": cookie.String()})
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"telegram"`) || !strings.Contains(listed.Body.String(), `"schema_version":1`) {
		t.Fatalf("list status=%d body=%s", listed.Code, listed.Body.String())
	}
	detail := request(handler, http.MethodGet, "/provider-types/telegram", "", "127.0.0.1:1234", map[string]string{"Cookie": cookie.String(), "Accept-Language": "zh-CN"})
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"bot_token"`) || !strings.Contains(detail.Body.String(), `"label":"Parse mode"`) {
		t.Fatalf("detail status=%d body=%s", detail.Code, detail.Body.String())
	}
	missing := request(handler, http.MethodGet, "/provider-types/missing", "", "127.0.0.1:1234", map[string]string{"Cookie": cookie.String()})
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d", missing.Code)
	}
}

func TestChannelAPISecretResponseAndLifecycle(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	setup := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", nil)
	if setup.Code != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setup.Code, setup.Body.String())
	}
	var setupBody struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &setupBody); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": setup.Result().Cookies()[0].String(), "X-CSRF-Token": setupBody.Data.CSRF}
	// 中文浏览器同样拿到英文诊断，表单可按结构化原因展示翻译。
	headers["Accept-Language"] = "zh-CN"
	missing := request(handler, http.MethodPost, "/channels", `{"name":"Missing token","provider_type":"telegram","config":{"chat_id":"chat-1"}}`, "127.0.0.1:1234", headers)
	if missing.Code != 422 || !strings.Contains(missing.Body.String(), `"bot_token":"This field is required"`) || !strings.Contains(missing.Body.String(), `"bot_token":{"reason":"REQUIRED"}`) {
		t.Fatalf("field errors: %s", missing.Body.String())
	}
	created := request(handler, http.MethodPost, "/channels", `{"name":"telegram one","short_id":"ops-1","provider_type":"telegram","config":{"bot_token":"api-secret-value","chat_id":"chat-1"}}`, "127.0.0.1:1234", headers)
	if created.Code != http.StatusCreated || strings.Contains(created.Body.String(), "api-secret-value") || !strings.Contains(created.Body.String(), `"masked":"********"`) {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var createdBody struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &createdBody); err != nil {
		t.Fatal(err)
	}
	id := createdBody.Data.ID
	listed := request(handler, http.MethodGet, "/channels", "", "127.0.0.1:1234", headers)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"short_id":"ops-1"`) || strings.Contains(listed.Body.String(), "api-secret-value") {
		t.Fatalf("list status=%d body=%s", listed.Code, listed.Body.String())
	}
	checkSummary := func(shortID string, archived bool) {
		t.Helper()
		got := request(handler, http.MethodGet, "/channels?view=summary", "", "127.0.0.1:1234", headers)
		var body struct {
			Data struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &body) != nil || len(body.Data.Items) != 1 {
			t.Fatalf("summary status=%d body=%s", got.Code, got.Body.String())
		}
		item := body.Data.Items[0]
		_, hasArchive := item["archived_at"]
		if len(item) != 6 || item["id"] != id || item["short_id"] != shortID || item["name"] != "telegram one" ||
			item["provider_type"] != "telegram" || item["enabled"] != false || !hasArchive || (item["archived_at"] != nil) != archived {
			t.Fatalf("unexpected channel summary: %v", item)
		}
	}
	checkSummary("ops-1", false)
	invalid := request(handler, http.MethodPut, "/channels/"+id, `{"short_id":"bad id"}`, "127.0.0.1:1234", headers)
	if invalid.Code != http.StatusUnprocessableEntity || !strings.Contains(invalid.Body.String(), `"reason":"CHANNEL_SHORT_ID_INVALID"`) {
		t.Fatalf("invalid short ID: %s", invalid.Body.String())
	}
	updated := request(handler, http.MethodPut, "/channels/"+id, `{"short_id":"ops_2"}`, "127.0.0.1:1234", headers)
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"short_id":"ops_2"`) {
		t.Fatalf("update short ID: %s", updated.Body.String())
	}
	checkSummary("ops_2", false)
	conflict := request(handler, http.MethodPost, "/channels", `{"name":"new","short_id":"ops-1","provider_type":"fake","config":{"mode":"success"}}`, "127.0.0.1:1234", headers)
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "CHANNEL_SHORT_ID_TAKEN") {
		t.Fatalf("retired ID conflict: %s", conflict.Body.String())
	}
	for _, allowed := range []string{`[]`, `["ops_2"]`, `["unknown"]`} {
		body := fmt.Sprintf(`{"name":"direct","scopes":["messages:send","messages:send:direct"],"allowed_channel_ids":%s}`, allowed)
		got := request(handler, http.MethodPost, "/api-tokens", body, "127.0.0.1:1234", headers)
		if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "allowed_channel_ids") {
			t.Fatalf("unexpected response for allowlist %s: %d", allowed, got.Code)
		}
	}
	immutable := request(handler, http.MethodPut, "/channels/"+id, `{"provider_type":"smtp"}`, "127.0.0.1:1234", headers)
	if immutable.Code != http.StatusConflict {
		t.Fatalf("immutable status=%d body=%s", immutable.Code, immutable.Body.String())
	}
	tested := request(handler, http.MethodPost, "/channels/"+id+"/test", `{}`, "127.0.0.1:1234", headers)
	if tested.Code != http.StatusAccepted || !strings.Contains(tested.Body.String(), `"status":"pending"`) {
		t.Fatalf("test status=%d body=%s", tested.Code, tested.Body.String())
	}
	archived := request(handler, http.MethodPost, "/channels/"+id+"/archive", `{}`, "127.0.0.1:1234", headers)
	if archived.Code != http.StatusOK {
		t.Fatalf("archive status=%d body=%s", archived.Code, archived.Body.String())
	}
	checkSummary("ops_2", true)
	enable := request(handler, http.MethodPost, "/channels/"+id+"/enable", `{}`, "127.0.0.1:1234", headers)
	if enable.Code != http.StatusConflict {
		t.Fatalf("archived enable status=%d body=%s", enable.Code, enable.Body.String())
	}
}

func TestTemplateAPISeedCloneUpdateAndPreview(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	setup := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", nil)
	var setupBody struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &setupBody); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": setup.Result().Cookies()[0].String(), "X-CSRF-Token": setupBody.Data.CSRF}
	listed := request(handler, http.MethodGet, "/templates", "", "127.0.0.1:1234", headers)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"builtin.generic.json"`) {
		t.Fatalf("list status=%d body=%s", listed.Code, listed.Body.String())
	}
	clone := request(handler, http.MethodPost, "/templates/builtin.generic.json/clone", `{}`, "127.0.0.1:1234", headers)
	if clone.Code != http.StatusCreated || !strings.Contains(clone.Body.String(), `"is_builtin":false`) {
		t.Fatalf("clone status=%d body=%s", clone.Code, clone.Body.String())
	}
	var cloneBody struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(clone.Body.Bytes(), &cloneBody); err != nil {
		t.Fatal(err)
	}
	updated := request(handler, http.MethodPut, "/templates/"+cloneBody.Data.ID, `{"name":"Custom JSON","provider_type":"generic_webhook","format":"json","body_template":"{\"source\":{{ json .Source }}}","extra_template_fields":{},"enabled":true}`, "127.0.0.1:1234", headers)
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"version":2`) {
		t.Fatalf("update status=%d body=%s", updated.Code, updated.Body.String())
	}
	preview := request(handler, http.MethodPost, "/templates/preview", `{"provider_type":"generic_webhook","draft":{"name":"Preview","provider_type":"generic_webhook","format":"json","body_template":"{\"server\":{{ json (metadata \"server.name\") }}}"},"message":{"id":"m1","title":"Alert","content":"Body","content_format":"text","level":"warning","source":"test","route_key":"ops","url":"","tags":["env:prod"],"metadata":{"server":{"name":"api-01"}},"created_at":"2026-08-01T00:00:00Z","scheduled_at":"2026-08-01T00:00:00Z"}}`, "127.0.0.1:1234", headers)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"server":"api-01"`) || !strings.Contains(preview.Body.String(), `"byte_length"`) {
		t.Fatalf("preview status=%d body=%s", preview.Code, preview.Body.String())
	}
	analyzed := request(handler, http.MethodPost, "/templates/analyze", `{"name":"Preview","provider_type":"fake","format":"text","body_template":"{{ .Title }} {{ upper .Content1 }}","variable_definitions":[]}`, "127.0.0.1:1234", headers)
	if analyzed.Code != http.StatusOK || !strings.Contains(analyzed.Body.String(), `"variables":["Content1"]`) {
		t.Fatalf("analyze status=%d body=%s", analyzed.Code, analyzed.Body.String())
	}
	customPreview := request(handler, http.MethodPost, "/templates/preview", `{"provider_type":"fake","draft":{"name":"Preview","provider_type":"fake","format":"text","body_template":"{{ .Content1 }}","variable_definitions":[{"name":"Content1","type":"text","required":true,"has_default":false}]},"message":{"id":"m1","title":"Alert","content":"Body","content_format":"text","level":"warning","source":"test","route_key":"ops","url":"","tags":[],"metadata":{"Content1":"自定义内容"},"created_at":"2026-08-01T00:00:00Z","scheduled_at":"2026-08-01T00:00:00Z"}}`, "127.0.0.1:1234", headers)
	if customPreview.Code != http.StatusOK || !strings.Contains(customPreview.Body.String(), "自定义内容") {
		t.Fatalf("custom preview status=%d body=%s", customPreview.Code, customPreview.Body.String())
	}
	invalid := request(handler, http.MethodPost, "/templates", `{"name":"Broken card","provider_type":"feishu_robot","format":"card","body_template":"{\"broken\":"}`, "127.0.0.1:1234", headers)
	if invalid.Code != http.StatusUnprocessableEntity || !strings.Contains(invalid.Body.String(), "line 1 column 1") {
		t.Fatalf("invalid status=%d body=%s", invalid.Code, invalid.Body.String())
	}
	archived := request(handler, http.MethodPost, "/templates/"+cloneBody.Data.ID+"/archive", `{}`, "127.0.0.1:1234", headers)
	if archived.Code != http.StatusOK {
		t.Fatalf("archive status=%d body=%s", archived.Code, archived.Body.String())
	}
	deleted := request(handler, http.MethodDelete, "/templates/"+cloneBody.Data.ID, ``, "127.0.0.1:1234", headers)
	if deleted.Code != http.StatusOK || !strings.Contains(deleted.Body.String(), `"deleted":true`) {
		t.Fatalf("delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}
}

func TestRoutePreviewEvaluatesUnpublishedDraft(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	setup := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", nil)
	if setup.Code != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setup.Code, setup.Body.String())
	}
	var setupBody struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &setupBody); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": setup.Result().Cookies()[0].String(), "X-CSRF-Token": setupBody.Data.CSRF}
	emptyRoute := request(handler, http.MethodPost, "/routes", `{"name":"Empty route","priority":5,"enabled":true,"stop_on_match":false,"match":{"all":[],"any":[],"none":[]},"targets":[]}`, "127.0.0.1:1234", headers)
	if emptyRoute.Code != http.StatusCreated || !strings.Contains(emptyRoute.Body.String(), `"targets":[]`) {
		t.Fatalf("empty route status=%d body=%s", emptyRoute.Code, emptyRoute.Body.String())
	}
	body := `{"rule":{"name":"Draft critical route","priority":10,"enabled":true,"stop_on_match":false,"match":{"all":[{"field":"level","op":"eq","value":"critical"}]},"targets":[]},"message":{"level":"critical","metadata":{}}}`
	preview := request(handler, http.MethodPost, "/routes/preview", body, "127.0.0.1:1234", headers)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"matched":true`) || !strings.Contains(preview.Body.String(), "Draft critical route") {
		t.Fatalf("preview status=%d body=%s", preview.Code, preview.Body.String())
	}
	invalid := request(handler, http.MethodPost, "/routes/preview", `{"rule":{"name":"Broken","priority":10,"enabled":true,"stop_on_match":false,"match":{"all":[{"field":"title","op":"regex","value":"("}]},"targets":[]},"message":{}}`, "127.0.0.1:1234", headers)
	if invalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid preview status=%d body=%s", invalid.Code, invalid.Body.String())
	}
	channel := request(handler, http.MethodPost, "/channels", `{"name":"route webhook","provider_type":"generic_webhook","config":{"url":"https://example.com/notify"}}`, "127.0.0.1:1234", headers)
	if channel.Code != http.StatusCreated {
		t.Fatalf("channel status=%d body=%s", channel.Code, channel.Body.String())
	}
	var channelBody struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(channel.Body.Bytes(), &channelBody); err != nil {
		t.Fatal(err)
	}
	createBody := fmt.Sprintf(`{"name":"Immediate route","priority":10,"enabled":true,"stop_on_match":false,"match":{"all":[{"field":"route_key","op":"eq","value":"ops"}]},"targets":[{"channel_id":%q,"template_id":"builtin.generic.json","enabled":true,"delivery_mode":"immediate","delivery_priority":0}]}`, channelBody.Data.ID)
	created := request(handler, http.MethodPost, "/routes", createBody, "127.0.0.1:1234", headers)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"aggregate_max_items":100`) || !strings.Contains(created.Body.String(), `"aggregate_overflow":"count_only"`) {
		t.Fatalf("create route status=%d body=%s", created.Code, created.Body.String())
	}
}

func TestAPITokenVaultUnlockRevealLockAndConfigurableTTL(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	setup := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", nil)
	if setup.Code != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setup.Code, setup.Body.String())
	}
	var setupBody struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &setupBody); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": setup.Result().Cookies()[0].String(), "X-CSRF-Token": setupBody.Data.CSRF}

	create1 := request(handler, http.MethodPost, "/api-tokens", `{"name":"Token A","scopes":["messages:send"]}`, "127.0.0.1:1234", headers)
	if create1.Code != http.StatusCreated || create1.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("create1 status=%d cache=%q body=%s", create1.Code, create1.Header().Get("Cache-Control"), create1.Body.String())
	}
	var tok1 struct {
		Data struct {
			ID         string `json:"id"`
			Token      string `json:"token"`
			Revealable bool   `json:"revealable"`
		} `json:"data"`
	}
	if err := json.Unmarshal(create1.Body.Bytes(), &tok1); err != nil {
		t.Fatal(err)
	}
	if !tok1.Data.Revealable || !strings.HasPrefix(tok1.Data.Token, "nr_live_") {
		t.Fatalf("unexpected create1 payload: %+v", tok1.Data)
	}

	create2 := request(handler, http.MethodPost, "/api-tokens", `{"name":"Token B","scopes":["messages:send"]}`, "127.0.0.1:1234", headers)
	if create2.Code != http.StatusCreated {
		t.Fatalf("create2 status=%d body=%s", create2.Code, create2.Body.String())
	}
	var tok2 struct {
		Data struct {
			ID    string `json:"id"`
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(create2.Body.Bytes(), &tok2); err != nil {
		t.Fatal(err)
	}

	listed := request(handler, http.MethodGet, "/api-tokens", "", "127.0.0.1:1234", headers)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"vault_initialized":true`) || !strings.Contains(listed.Body.String(), `"reveal_ttl_seconds":120`) {
		t.Fatalf("list tokens status=%d body=%s", listed.Code, listed.Body.String())
	}

	// Locked reveal returns 403 VAULT_LOCKED.
	lockedReveal := request(handler, http.MethodPost, "/api-tokens/"+tok1.Data.ID+"/reveal", `{}`, "127.0.0.1:1234", headers)
	if lockedReveal.Code != http.StatusForbidden || !strings.Contains(lockedReveal.Body.String(), `"VAULT_LOCKED"`) {
		t.Fatalf("locked reveal status=%d body=%s", lockedReveal.Code, lockedReveal.Body.String())
	}

	// Wrong password returns 401 INVALID_CREDENTIALS.
	badUnlock := request(handler, http.MethodPost, "/api-tokens/unlock", `{"password":"wrong password value"}`, "127.0.0.1:1234", headers)
	if badUnlock.Code != http.StatusUnauthorized || !strings.Contains(badUnlock.Body.String(), `"INVALID_CREDENTIALS"`) {
		t.Fatalf("bad unlock status=%d body=%s", badUnlock.Code, badUnlock.Body.String())
	}

	// Valid password unlocks vault and reveals both tokens.
	unlocked := request(handler, http.MethodPost, "/api-tokens/unlock", `{"password":"correct horse battery"}`, "127.0.0.1:1234", headers)
	if unlocked.Code != http.StatusOK || unlocked.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unlock status=%d cache=%q body=%s", unlocked.Code, unlocked.Header().Get("Cache-Control"), unlocked.Body.String())
	}
	var unlockBody struct {
		Data struct {
			GrantToken       string `json:"grant_token"`
			ExpiresInSeconds int    `json:"expires_in_seconds"`
		} `json:"data"`
	}
	if err := json.Unmarshal(unlocked.Body.Bytes(), &unlockBody); err != nil {
		t.Fatal(err)
	}
	if unlockBody.Data.GrantToken == "" || unlockBody.Data.ExpiresInSeconds != 120 {
		t.Fatalf("unexpected unlock body: %+v", unlockBody.Data)
	}

	revealHeaders := map[string]string{
		"Cookie":              headers["Cookie"],
		"X-CSRF-Token":        headers["X-CSRF-Token"],
		"X-Token-Vault-Grant": unlockBody.Data.GrantToken,
	}
	for id, want := range map[string]string{tok1.Data.ID: tok1.Data.Token, tok2.Data.ID: tok2.Data.Token} {
		rec := request(handler, http.MethodPost, "/api-tokens/"+id+"/reveal", `{}`, "127.0.0.1:1234", revealHeaders)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("reveal %s status=%d cache=%q body=%s", id, rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
		}
	}

	// Lock invalidates grant.
	lockResp := request(handler, http.MethodPost, "/api-tokens/lock", `{}`, "127.0.0.1:1234", revealHeaders)
	if lockResp.Code != http.StatusOK {
		t.Fatalf("lock status=%d body=%s", lockResp.Code, lockResp.Body.String())
	}
	afterLock := request(handler, http.MethodPost, "/api-tokens/"+tok1.Data.ID+"/reveal", `{}`, "127.0.0.1:1234", revealHeaders)
	if afterLock.Code != http.StatusForbidden {
		t.Fatalf("reveal after lock status=%d body=%s", afterLock.Code, afterLock.Body.String())
	}

	// Update settings token_reveal_ttl_seconds to 300 and verify next unlock uses 300s.
	getSettings := request(handler, http.MethodGet, "/settings", "", "127.0.0.1:1234", headers)
	if getSettings.Code != http.StatusOK {
		t.Fatalf("get settings status=%d body=%s", getSettings.Code, getSettings.Body.String())
	}
	var settingsEnvelope struct {
		Data management.Settings `json:"data"`
	}
	if err := json.Unmarshal(getSettings.Body.Bytes(), &settingsEnvelope); err != nil {
		t.Fatal(err)
	}
	settingsEnvelope.Data.TokenRevealTTLSeconds = 300
	payload, _ := json.Marshal(settingsEnvelope.Data)
	putSettings := request(handler, http.MethodPut, "/settings", string(payload), "127.0.0.1:1234", headers)
	if putSettings.Code != http.StatusOK || !strings.Contains(putSettings.Body.String(), `"token_reveal_ttl_seconds":300`) {
		t.Fatalf("put settings status=%d body=%s", putSettings.Code, putSettings.Body.String())
	}
	unlocked300 := request(handler, http.MethodPost, "/api-tokens/unlock", `{"password":"correct horse battery"}`, "127.0.0.1:1234", headers)
	if unlocked300.Code != http.StatusOK || !strings.Contains(unlocked300.Body.String(), `"expires_in_seconds":300`) {
		t.Fatalf("unlock with 300s TTL status=%d body=%s", unlocked300.Code, unlocked300.Body.String())
	}

	// Out-of-bounds TTL rejected.
	settingsEnvelope.Data.TokenRevealTTLSeconds = 10
	invalidPayload, _ := json.Marshal(settingsEnvelope.Data)
	badSettings := request(handler, http.MethodPut, "/settings", string(invalidPayload), "127.0.0.1:1234", headers)
	if badSettings.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid TTL status=%d body=%s", badSettings.Code, badSettings.Body.String())
	}
}

func TestAuthEndpointsReturnBuildInfo(t *testing.T) {
	previous := buildinfo.Current()
	buildinfo.Version = "v1.2.3"
	buildinfo.Commit = "010d23d45678"
	buildinfo.BuildTime = "2026-12-16T17:24:00Z"
	t.Cleanup(func() {
		buildinfo.Version = previous.Version
		buildinfo.Commit = previous.Commit
		buildinfo.BuildTime = previous.BuildTime
	})

	handler := testHandler(t, Config{BindLoopback: true})

	// Unauthenticated /auth/me must not leak build_info.
	unauth := request(handler, http.MethodGet, "/auth/me", "", "127.0.0.1:1234", nil)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /auth/me status = %d", unauth.Code)
	}

	assertBuildInfo := func(t *testing.T, body []byte, label string) {
		t.Helper()
		var envelope struct {
			Data struct {
				BuildInfo buildinfo.Info `json:"build_info"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatalf("%s unmarshal: %v", label, err)
		}
		got := envelope.Data.BuildInfo
		if got.Version != "v1.2.3" || got.Commit != "010d23d45678" || got.BuildTime != "2026-12-16T17:24:00Z" {
			t.Fatalf("%s unexpected build_info: %+v", label, got)
		}
	}

	setupResp := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", nil)
	if setupResp.Code != http.StatusCreated {
		t.Fatalf("setup status = %d body=%s", setupResp.Code, setupResp.Body.String())
	}
	assertBuildInfo(t, setupResp.Body.Bytes(), "setup")

	sessionCookie := setupResp.Result().Cookies()[0].String()
	meResp := request(handler, http.MethodGet, "/auth/me", "", "127.0.0.1:1234", map[string]string{"Cookie": sessionCookie})
	if meResp.Code != http.StatusOK {
		t.Fatalf("/auth/me status = %d body=%s", meResp.Code, meResp.Body.String())
	}
	assertBuildInfo(t, meResp.Body.Bytes(), "me")

	loginResp := request(handler, http.MethodPost, "/auth/login", `{"username":"admin","password":"correct horse battery"}`, "127.0.0.1:1234", nil)
	if loginResp.Code != http.StatusOK {
		t.Fatalf("/auth/login status = %d body=%s", loginResp.Code, loginResp.Body.String())
	}
	assertBuildInfo(t, loginResp.Body.Bytes(), "login")
}

func TestPairingRequiresSingleUseReauthAndHidesSeed(t *testing.T) {
	handler := testHandlerWithPush(t, Config{BindLoopback: true}, true)
	const remote = "127.0.0.1:1234"
	setup := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, remote, nil)
	var body struct {
		Data struct {
			CSRF              string `json:"csrf_token"`
			ID, Token, Secret string
			Version           int
			Fingerprint       string `json:"server_spki_sha256"`
		}
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": setup.Result().Cookies()[0].String()}
	post := func(path, input string, expected int) *httptest.ResponseRecorder {
		t.Helper()
		result := request(handler, http.MethodPost, path, input, remote, headers)
		if result.Code != expected {
			t.Fatalf("%s: %d want %d", path, result.Code, expected)
		}
		if err := json.Unmarshal(result.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return result
	}
	post("/channels/test/device/pair", "{}", http.StatusForbidden)
	headers["X-CSRF-Token"] = body.Data.CSRF
	post("/channels", `{"name":"device","provider_type":"notifyrelay","config":{}}`, http.StatusCreated)
	path := "/channels/" + body.Data.ID + "/device"
	post(path+"/pair", "{}", http.StatusForbidden)
	post("/auth/re-auth", `{"password":"correct horse battery"}`, http.StatusOK)
	headers["X-Reauth-Token"] = body.Data.Token
	pair := post(path+"/pair", "{}", http.StatusOK)
	if pair.Header().Get("Cache-Control") != "no-store" || len(body.Data.Secret) != 43 || body.Data.Version != 3 || len(body.Data.Fingerprint) != 43 {
		t.Fatal("invalid QR response or cache policy")
	}
	seed := body.Data.Secret
	post(path+"/pair", "{}", http.StatusForbidden)
	post(path+"/revoke", "{}", http.StatusForbidden)
	post(path+"/routes", "{}", http.StatusForbidden)
	status := request(handler, http.MethodGet, path, "", remote, headers)
	if status.Code != 200 || strings.Contains(status.Body.String(), seed) || strings.Contains(status.Body.String(), `"secret"`) || !strings.Contains(status.Body.String(), `"paired":false`) {
		t.Fatal("unexpected device status or exposed pairing secret")
	}
	list := request(handler, http.MethodGet, "/devices", "", remote, headers)
	if list.Code != http.StatusOK || list.Header().Get("Cache-Control") != "no-store" || !strings.Contains(list.Body.String(), `"channel_name":"device"`) || strings.Contains(list.Body.String(), seed) || strings.Contains(list.Body.String(), `"device_id"`) {
		t.Fatal("unexpected device list or sensitive data")
	}
	if anonymous := request(handler, http.MethodGet, "/devices", "", remote, nil); anonymous.Code != http.StatusUnauthorized {
		t.Fatal(anonymous.Code)
	}
	post(path+"/cancel", "{}", http.StatusOK)
	post(path+"/cancel", "{}", http.StatusConflict)
}

func settingsClient(t *testing.T, handler http.Handler) func(map[string]any, int) map[string]any {
	t.Helper()
	const remote = "127.0.0.1:1234"
	setup := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, remote, nil)
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": setup.Result().Cookies()[0].String(), "X-CSRF-Token": resp.Data["csrf_token"].(string)}
	return func(body map[string]any, want int) map[string]any {
		t.Helper()
		method := http.MethodGet
		var raw []byte
		if body != nil {
			method = http.MethodPut
			raw, _ = json.Marshal(body)
		}
		rec := request(handler, method, "/settings", string(raw), remote, headers)
		if rec.Code != want {
			t.Fatalf("got %d want %d", rec.Code, want)
		}
		resp.Data = nil
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Data
	}
}

func TestSiteSettingsAndPublicLoginConfig(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	settings := settingsClient(t, handler)
	checkPublic := func(title, description string) {
		t.Helper()
		rec := request(handler, http.MethodGet, "/auth/login-config", "", "127.0.0.1:1234", nil)
		var result struct {
			Data map[string]any `json:"data"`
		}
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(rec.Body.Bytes(), &result) != nil {
			t.Fatalf("login config: %d %s", rec.Code, rec.Body)
		}
		data := result.Data
		if len(data) != 4 || data["site_title"] != title || data["site_description"] != description ||
			data["turnstile_enabled"] != false || data["turnstile_site_key"] != "" {
			t.Fatalf("unexpected public settings: %v", data)
		}
	}
	checkPublic("", "")
	value := settings(nil, 200)
	title, description := strings.Repeat("📬", 64), strings.Repeat("界", 256)
	value["site_title"], value["site_description"] = " "+title+" ", description+"\n"
	value["turnstile_secret_key"] = "private"
	saved := settings(value, 200)
	if saved["site_title"] != title || saved["site_description"] != description {
		t.Fatal("site settings were not trimmed")
	}
	checkPublic(title, description)
	saved["site_title"] = title + "界"
	settings(saved, 422)
	saved["site_title"], saved["site_description"] = "new", description+"界"
	settings(saved, 422)
	delete(saved, "site_title")
	delete(saved, "site_description")
	settings(saved, 200)
	checkPublic(title, description)
	saved["site_title"] = "  "
	settings(saved, 200)
	checkPublic("", description)
	saved["site_description"] = ""
	settings(saved, 200)
	checkPublic("", "")
}

func TestWSSSettingsConfirmationAndLegacyPUT(t *testing.T) {
	settings := settingsClient(t, testHandler(t, Config{BindLoopback: true}))
	value := settings(nil, 200)
	if value["agent_wss_inner_tls"] != true || value["push_wss_inner_tls"] != true || value["push_transport_mode"] != "tcp" || value["push_wss_max_heartbeat"] != float64(60) {
		t.Fatal("unsafe push defaults")
	}
	value["ingest_memory_budget_mib"] = 15
	settings(value, 422)
	value["ingest_memory_budget_mib"] = 96
	value["agent_wss_inner_tls"] = false
	settings(value, 422)
	if settings(nil, 200)["agent_wss_inner_tls"] != true {
		t.Fatal("unconfirmed agent downgrade persisted")
	}
	value["confirm_wss_proxy_access"] = true
	value = settings(value, 200)
	if value["agent_wss_inner_tls"] != false || value["push_wss_inner_tls"] != true {
		t.Fatal("agent policy must be independent of device policy")
	}
	value["push_enabled"], value["push_transport_mode"] = true, "wss"
	settings(value, 422)
	value["push_wss_url"] = "wss://push.example.org/v2/push"
	value["push_wss_inner_tls"] = false
	settings(value, 422)
	if settings(nil, 200)["push_wss_inner_tls"] != true {
		t.Fatal("unconfirmed downgrade persisted")
	}
	value["confirm_wss_proxy_access"] = true
	value = settings(value, 200)
	if _, ok := value["confirm_wss_proxy_access"]; ok {
		t.Fatal("retained confirmation")
	}
	for _, key := range []string{"ingest_memory_budget_mib", "agent_wss_inner_tls", "push_transport_mode", "push_wss_url", "push_wss_inner_tls", "push_wss_max_heartbeat"} {
		delete(value, key)
	}
	saved := settings(value, 200)
	if saved["ingest_memory_budget_mib"] != float64(96) || saved["agent_wss_inner_tls"] != false || saved["push_transport_mode"] != "wss" || saved["push_wss_inner_tls"] != false || saved["push_wss_url"] != "wss://push.example.org/v2/push" {
		t.Fatal("older client overwrote transport policy")
	}
	saved["push_transport_mode"] = "auto"
	settings(saved, 422)
}

func TestRouteSetAdminRoundTrip(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	const remote = "127.0.0.1:1234"
	setup := request(handler, http.MethodPost, "/setup", `{"username":"admin","password":"correct horse battery"}`, remote, nil)
	var body struct {
		Data struct {
			CSRF    string `json:"csrf_token"`
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": setup.Result().Cookies()[0].String(), "X-CSRF-Token": body.Data.CSRF}
	list := request(handler, http.MethodGet, "/routes", "", remote, headers)
	if err := json.Unmarshal(list.Body.Bytes(), &body); err != nil || body.Data.Version == "" {
		t.Fatalf("no version: %s", list.Body)
	}
	old := fmt.Sprintf(`{"version":%q,"items":[],"layout":{"rules":[],"channels":{}}}`, body.Data.Version)
	if res := request(handler, http.MethodPost, "/routes/apply", old, remote, headers); res.Code != 400 {
		t.Fatalf("old canvas format: %s", res.Body)
	}
	set := fmt.Sprintf(`{"version":%q,"items":[{"name":"draft","priority":10,"enabled":true,"match":{},"targets":[]}],"layout":{"rules":[{"x":10,"y":20}],"channel_nodes":{},"target_nodes":[[]]}}`, body.Data.Version)
	preview := request(handler, http.MethodPost, "/routes/preview-set", strings.TrimSuffix(set, "}")+`,"message":{"level":"info"}}`, remote, headers)
	if preview.Code != 200 || !strings.Contains(preview.Body.String(), `"status":"matched"`) {
		t.Fatalf("preview: %s", preview.Body)
	}
	apply := request(handler, http.MethodPost, "/routes/apply", set, remote, headers)
	if apply.Code != 200 || !strings.Contains(apply.Body.String(), `"name":"draft"`) || !strings.Contains(apply.Body.String(), `"target_nodes":[[]]`) {
		t.Fatalf("apply: %s", apply.Body)
	}
	stale := request(handler, http.MethodPost, "/routes/apply", set, remote, headers)
	if stale.Code != 409 || !strings.Contains(stale.Body.String(), "ROUTE_VERSION_CONFLICT") {
		t.Fatalf("conflict: %s", stale.Body)
	}
}

func TestUpdateAuthorizationAndTaskBinding(t *testing.T) {
	handler := testHandler(t, Config{BindLoopback: true})
	const remote = "127.0.0.1:1234"
	if r := request(handler, "GET", "/updates", "", remote, nil); r.Code != 401 {
		t.Fatal("anonymous status", r.Code)
	}
	setup := request(handler, "POST", "/setup", `{"username":"admin","password":"correct horse battery"}`, remote, nil)
	var body struct {
		Data struct {
			CSRF  string `json:"csrf_token"`
			Token string
		}
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": setup.Result().Cookies()[0].String()}
	const input = `{"target_version":"v1.2.3","task_id":"stale"}`
	restart := func(want int) {
		t.Helper()
		r := request(handler, "POST", "/updates/restart", input, remote, headers)
		if r.Code != want {
			t.Fatalf("got %d want %d: %s", r.Code, want, r.Body.String())
		}
	}
	restart(403)
	headers["X-CSRF-Token"] = body.Data.CSRF
	restart(403)
	grant := request(handler, "POST", "/auth/re-auth", `{"password":"correct horse battery"}`, remote, headers)
	if err := json.Unmarshal(grant.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	headers["X-Reauth-Token"] = body.Data.Token
	restart(409)
	restart(403)
	if r := request(handler, "POST", "/updates/download", input, remote, headers); r.Code != 409 {
		t.Fatal("accepted unchecked version", r.Code)
	}
}
