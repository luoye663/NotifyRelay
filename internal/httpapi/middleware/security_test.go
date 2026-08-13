package middleware

import (
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSecurityHeadersCoverErrorsPanicsAndHTTPS(t *testing.T) {
	tests := []struct {
		name    string
		handler http.Handler
		tls     bool
		proto   string
	}{
		{"not found", http.NotFoundHandler(), false, ""},
		{"panic", Recoverer(slog.New(slog.NewJSONHandler(io.Discard, nil)))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("canary") })), false, ""},
		{"direct TLS", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), true, ""},
		{"trusted HTTPS proxy", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), false, "https"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := Security()(test.handler)
			req := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/missing", nil)
			req.RemoteAddr = "127.0.0.1:1000"
			if test.tls {
				req.TLS = &tls.ConnectionState{}
			}
			if test.proto != "" {
				req.Header.Set("X-Forwarded-Proto", test.proto)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)
			for name, want := range map[string]string{
				"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Referrer-Policy": "no-referrer",
				"Permissions-Policy": "camera=(), microphone=(), geolocation=()", "Content-Security-Policy": contentSecurityPolicy,
			} {
				if got := recorder.Header().Get(name); got != want {
					t.Fatalf("%s=%q want=%q", name, got, want)
				}
			}
			wantHSTS := test.tls || test.proto == "https"
			if got := recorder.Header().Get("Strict-Transport-Security"); (got != "") != wantHSTS {
				t.Fatalf("HSTS=%q want present=%v", got, wantHSTS)
			}
			if recorder.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("CORS header was added by default")
			}
		})
	}
}

func TestForwardedClientAndSafeFallback(t *testing.T) {
	tests := []struct{ name, remote, xff, want string }{
		{"IPv4", "10.0.0.3:1", "198.51.100.8", "198.51.100.8"},
		{"mapped IPv4", "10.0.0.3:1", "::ffff:198.51.100.8", "198.51.100.8"},
		{"IPv6", "[2001:db8:1::3]:1", "2001:4860:4860::8888", "2001:4860:4860::8888"},
		{"chain", "10.0.0.3:1", "198.51.100.8, 10.0.0.2", "10.0.0.3"},
		{"malformed", "10.0.0.3:1", "attacker", "10.0.0.3"},
		{"zone", "10.0.0.3:1", "fe80::1%eth0", "10.0.0.3"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got string
			handler := Security()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientIP(r) }))
			req := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/", nil)
			req.RemoteAddr = test.remote
			req.Header.Set("X-Forwarded-For", test.xff)
			handler.ServeHTTP(httptest.NewRecorder(), req)
			if got != test.want {
				t.Fatalf("client IP=%q want=%q", got, test.want)
			}
		})
	}
	multi := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/", nil)
	multi.RemoteAddr = "10.0.0.3:1"
	multi.Header.Add("X-Forwarded-For", "198.51.100.1")
	multi.Header.Add("X-Forwarded-For", "198.51.100.2")
	var got string
	Security()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientIP(r) })).ServeHTTP(httptest.NewRecorder(), multi)
	if got != "10.0.0.3" {
		t.Fatalf("multiple header lines did not safely fall back: %q", got)
	}
}

func TestForwardedProtoRequiresValidSingleValue(t *testing.T) {
	for _, test := range []struct {
		name, remote string
		values       []string
		wantHTTPS    bool
	}{
		{"HTTPS", "10.0.0.1:1", []string{"https"}, true},
		{"HTTPS from public peer", "192.0.2.1:1", []string{"https"}, true},
		{"comma list", "10.0.0.1:1", []string{"https,http"}, false},
		{"multiple lines", "10.0.0.1:1", []string{"https", "http"}, false},
		{"invalid", "10.0.0.1:1", []string{"javascript"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var secure bool
			handler := Security()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { secure = IsHTTPS(r) }))
			request := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/", nil)
			request.RemoteAddr = test.remote
			for _, value := range test.values {
				request.Header.Add("X-Forwarded-Proto", value)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if secure != test.wantHTTPS || (recorder.Header().Get("Strict-Transport-Security") != "") != test.wantHTTPS {
				t.Fatalf("secure=%v HSTS=%q wantHTTPS=%v", secure, recorder.Header().Get("Strict-Transport-Security"), test.wantHTTPS)
			}
		})
	}
}

func TestOriginMatchesResolvedRequest(t *testing.T) {
	tests := []struct {
		name, origin, fetchSite, host string
		want                          bool
	}{
		{"same origin", "https://notifyrelay.test", "", "notifyrelay.test", true},
		{"scheme mismatch", "http://notifyrelay.test", "", "notifyrelay.test", false},
		{"null", "null", "", "notifyrelay.test", false},
		{"userinfo", "https://user@notifyrelay.test", "", "notifyrelay.test", false},
		{"cross site fetch", "", "cross-site", "notifyrelay.test", false},
		{"CLI", "", "", "notifyrelay.test", true},
		{"ambiguous host", "", "", "notifyrelay.test,evil.test", false},
		{"malformed IPv6 host", "", "", "2001:db8::zz", false},
		{"explicit port", "https://public.test:8443", "", "public.test:8443", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got bool
			handler := Security()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ValidSameOrigin(r) }))
			req := httptest.NewRequest(http.MethodPost, "https://notifyrelay.test/api", nil)
			req.Host, req.TLS = test.host, &tls.ConnectionState{}
			if test.origin != "" {
				req.Header.Set("Origin", test.origin)
			}
			req.Header.Set("Sec-Fetch-Site", test.fetchSite)
			handler.ServeHTTP(httptest.NewRecorder(), req)
			if got != test.want {
				t.Fatalf("ValidSameOrigin=%v want=%v", got, test.want)
			}
		})
	}
	var valid bool
	handler := Security()(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) { valid = ValidSameOrigin(request) }))
	request := httptest.NewRequest(http.MethodPost, "https://notifyrelay.test/api", nil)
	request.TLS = &tls.ConnectionState{}
	request.Header.Add("Origin", "https://notifyrelay.test")
	request.Header.Add("Origin", "https://evil.test")
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if valid {
		t.Fatal("multiple Origin header lines were accepted")
	}
}

func TestOriginUsesForwardedScheme(t *testing.T) {
	for _, test := range []struct {
		name, proto, origin string
		want                bool
	}{
		{"HTTPS matches", "https", "https://public.test", true},
		{"HTTPS mismatch", "https", "http://public.test", false},
		{"HTTP matches", "http", "http://public.test", true},
		{"invalid proto falls back to HTTP", "javascript", "http://public.test", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var valid bool
			handler := Security()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { valid = ValidSameOrigin(r) }))
			request := httptest.NewRequest(http.MethodPost, "http://public.test/api", nil)
			if test.proto != "" {
				request.Header.Set("X-Forwarded-Proto", test.proto)
			}
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			handler.ServeHTTP(httptest.NewRecorder(), request)
			if valid != test.want {
				t.Fatalf("ValidSameOrigin=%v want=%v", valid, test.want)
			}
		})
	}
}
