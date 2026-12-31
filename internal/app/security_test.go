package app

import (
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
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/httpapi"
)

func TestAllAdminMutationsRequireSessionOriginAndCSRF(t *testing.T) {
	application, err := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), clock.System{}, &securityIDs{}, openTestDatabase(t), testSecretManager(t), time.UTC, false, httpapi.Config{BindLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	handler := application.server.Handler
	sessionCookie := setupSecuritySession(t, handler)
	mutations := []struct{ method, path string }{
		{http.MethodPost, "/auth/logout"}, {http.MethodPost, "/auth/password"}, {http.MethodPost, "/auth/re-auth"}, {http.MethodDelete, "/auth/sessions/id"},
		{http.MethodPost, "/api-tokens"}, {http.MethodPut, "/api-tokens/id"}, {http.MethodPost, "/api-tokens/id/rotate"}, {http.MethodPost, "/api-tokens/id/revoke"}, {http.MethodDelete, "/api-tokens/id"},
		{http.MethodPost, "/channels"}, {http.MethodPut, "/channels/id"}, {http.MethodPost, "/channels/id/enable"}, {http.MethodPost, "/channels/id/disable"}, {http.MethodPost, "/channels/id/archive"}, {http.MethodPost, "/channels/id/clone"}, {http.MethodPost, "/channels/id/test"},
		{http.MethodPost, "/templates"}, {http.MethodPut, "/templates/id"}, {http.MethodPost, "/templates/id/clone"}, {http.MethodPost, "/templates/id/archive"}, {http.MethodPost, "/templates/preview"},
		{http.MethodPost, "/routes"}, {http.MethodPut, "/routes/id"}, {http.MethodDelete, "/routes/id"}, {http.MethodPost, "/routes/reorder"}, {http.MethodPost, "/routes/test-match"}, {http.MethodPost, "/routes/preview-set"}, {http.MethodPost, "/routes/apply"},
		{http.MethodPost, "/deliveries/id/retry-now"}, {http.MethodPost, "/deliveries/id/replay"}, {http.MethodPost, "/deliveries/id/cancel"}, {http.MethodPost, "/dead-letters/replay-batch"}, {http.MethodPost, "/dead-letters/cancel-batch"},
		{http.MethodPost, "/digest-buckets/id/close"}, {http.MethodPost, "/digest-buckets/id/retry"}, {http.MethodPost, "/messages/id/cancel"}, {http.MethodPut, "/settings"},
		{http.MethodPost, "/maintenance/checkpoint"}, {http.MethodPost, "/maintenance/integrity-check"}, {http.MethodPost, "/backups"},
	}
	for _, mutation := range mutations {
		t.Run(mutation.method+" "+mutation.path, func(t *testing.T) {
			request := securityRequest(mutation.method, mutation.path, `{}`)
			unauthenticated := httptest.NewRecorder()
			handler.ServeHTTP(unauthenticated, request)
			if unauthenticated.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated status=%d body=%s", unauthenticated.Code, unauthenticated.Body.String())
			}
			request = securityRequest(mutation.method, mutation.path, `{}`)
			request.AddCookie(sessionCookie)
			withoutCSRF := httptest.NewRecorder()
			handler.ServeHTTP(withoutCSRF, request)
			if withoutCSRF.Code != http.StatusForbidden {
				t.Fatalf("missing CSRF status=%d body=%s", withoutCSRF.Code, withoutCSRF.Body.String())
			}
		})
	}
}

func TestAdminQueryInjectionInputsNeverExposeInternalErrors(t *testing.T) {
	database := openTestDatabase(t)
	application, err := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), clock.System{}, &securityIDs{}, database, testSecretManager(t), time.UTC, false, httpapi.Config{BindLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	handler := application.server.Handler
	sessionCookie := setupSecuritySession(t, handler)
	paths := []string{
		"/messages?q=%22%20OR%201%3D1--", "/messages?q=%2A%20NEAR%20%28secret%29", "/messages?status=x%27%20OR%201%3D1--", "/messages?cursor=eyJ0aW1lX21zIjoxLCJpZCI6IngifQ.trailing",
		"/deliveries?status=x%27%3BSELECT%20randomblob%28100000000%29--", "/deliveries?provider=%00", "/deliveries?from_ms=9223372036854775808", "/dead-letters?cursor=%7Bbad",
		"/audit-logs?action=x%27%20UNION%20SELECT", "/audit-logs?resource=..%2F..%2Fetc%2Fpasswd", "/digest-buckets?status=x%27%20OR%201%3D1&limit=999999999999999999999",
	}
	for _, path := range paths {
		request := securityRequest(http.MethodGet, path, "")
		request.AddCookie(sessionCookie)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code >= 500 || strings.Contains(strings.ToLower(response.Body.String()), "sqlite") || strings.Contains(response.Body.String(), database.DataDir) || strings.Contains(strings.ToLower(response.Body.String()), "postgres") || !json.Valid(response.Body.Bytes()) {
			t.Fatalf("path=%s status=%d body=%s", path, response.Code, response.Body.String())
		}
	}
}

func setupSecuritySession(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	request := securityRequest(http.MethodPost, "/setup", `{"username":"Admin","password":"correct horse battery"}`)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == auth.SessionCookieName {
			return cookie
		}
	}
	t.Fatal("setup did not return session cookie")
	return nil
}

func securityRequest(method, path, body string) *http.Request {
	request := httptest.NewRequest(method, "http://notifyrelay.test/api/admin/v1"+path, strings.NewReader(body))
	request.RemoteAddr, request.Host = "127.0.0.1:1000", "notifyrelay.test"
	return request
}

type securityIDs struct {
	mu sync.Mutex
	n  int
}

func (g *securityIDs) New() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n++
	return fmt.Sprintf("security-id-%04d", g.n), nil
}
