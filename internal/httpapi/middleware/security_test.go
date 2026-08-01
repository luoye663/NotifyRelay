package middleware

import (
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestSecurityHeadersCoverErrorsPanicsAndHTTPS(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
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
			handler := Security(SecurityConfig{TrustedProxies: trusted})(test.handler)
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

func TestTrustedProxyChainAndSafeFallback(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("2001:db8:1::/48")}
	tests := []struct{ name, remote, xff, want string }{
		{"untrusted spoof", "192.0.2.10:1", "198.51.100.8", "192.0.2.10"},
		{"multiple proxies", "10.0.0.3:1", "198.51.100.8, 10.0.0.1, 10.0.0.2", "198.51.100.8"},
		{"spoofed left value", "10.0.0.3:1", "203.0.113.9, 198.51.100.8, 10.0.0.2", "198.51.100.8"},
		{"malformed", "10.0.0.3:1", "attacker, 10.0.0.2", "10.0.0.3"},
		{"mapped remote", "[::ffff:10.0.0.3]:1", "::ffff:198.51.100.8", "198.51.100.8"},
		{"IPv6", "[2001:db8:1::3]:1", "2001:4860:4860::8888, 2001:db8:1::2", "2001:4860:4860::8888"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got string
			handler := Security(SecurityConfig{TrustedProxies: trusted})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientIP(r) }))
			req := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/", nil)
			req.RemoteAddr = test.remote
			req.Header.Set("X-Forwarded-For", test.xff)
			handler.ServeHTTP(httptest.NewRecorder(), req)
			if got != test.want {
				t.Fatalf("client IP=%q want=%q", got, test.want)
			}
		})
	}
	request := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/", nil)
	request.RemoteAddr = "10.0.0.3:1"
	request.Header.Set("X-Forwarded-For", strings.Repeat("1.1.1.1,", maxForwardedHops+1))
	var got string
	Security(SecurityConfig{TrustedProxies: trusted})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientIP(r) })).ServeHTTP(httptest.NewRecorder(), request)
	if got != "10.0.0.3" {
		t.Fatalf("overlong chain did not safely fall back: %q", got)
	}
	multi := httptest.NewRequest(http.MethodGet, "http://notifyrelay.test/", nil)
	multi.RemoteAddr = "10.0.0.3:1"
	multi.Header.Add("X-Forwarded-For", "198.51.100.1")
	multi.Header.Add("X-Forwarded-For", "198.51.100.2")
	Security(SecurityConfig{TrustedProxies: trusted})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientIP(r) })).ServeHTTP(httptest.NewRecorder(), multi)
	if got != "10.0.0.3" {
		t.Fatalf("multiple header lines did not safely fall back: %q", got)
	}
}

func TestForwardedProtoRequiresTrustedSingleValue(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for _, test := range []struct {
		name, remote string
		values       []string
		wantHTTPS    bool
	}{
		{"trusted", "10.0.0.1:1", []string{"https"}, true},
		{"untrusted spoof", "192.0.2.1:1", []string{"https"}, false},
		{"comma list", "10.0.0.1:1", []string{"https,http"}, false},
		{"multiple lines", "10.0.0.1:1", []string{"https", "http"}, false},
		{"invalid", "10.0.0.1:1", []string{"javascript"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var secure bool
			handler := Security(SecurityConfig{TrustedProxies: trusted})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { secure = IsHTTPS(r) }))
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

func TestOriginHostAndPublicBaseURL(t *testing.T) {
	tests := []struct {
		name, origin, fetchSite, host, public string
		want                                  bool
	}{
		{"same origin", "https://notifyrelay.test", "", "notifyrelay.test", "", true},
		{"scheme mismatch", "http://notifyrelay.test", "", "notifyrelay.test", "", false},
		{"null", "null", "", "notifyrelay.test", "", false},
		{"userinfo", "https://user@notifyrelay.test", "", "notifyrelay.test", "", false},
		{"cross site fetch", "", "cross-site", "notifyrelay.test", "", false},
		{"CLI", "", "", "notifyrelay.test", "", true},
		{"ambiguous host", "", "", "notifyrelay.test,evil.test", "", false},
		{"malformed IPv6 host", "", "", "2001:db8::zz", "", false},
		{"public lock accepted", "https://public.test:8443", "", "public.test:8443", "https://public.test:8443", true},
		{"public internal host rejected", "https://public.test:8443", "", "internal:8080", "https://public.test:8443", false},
		{"public lock rejected", "https://internal:8080", "", "internal:8080", "https://public.test:8443", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got bool
			handler := Security(SecurityConfig{PublicBaseURL: test.public})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ValidSameOrigin(r) }))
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
	handler := Security(SecurityConfig{})(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) { valid = ValidSameOrigin(request) }))
	request := httptest.NewRequest(http.MethodPost, "https://notifyrelay.test/api", nil)
	request.TLS = &tls.ConnectionState{}
	request.Header.Add("Origin", "https://notifyrelay.test")
	request.Header.Add("Origin", "https://evil.test")
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if valid {
		t.Fatal("multiple Origin header lines were accepted")
	}
}

func TestPublicBaseURLRequiresResolvedScheme(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for _, test := range []struct {
		name, public, remote, proto, origin string
		tls                                 bool
		want                                bool
	}{
		{"direct HTTPS", "https://public.test", "192.0.2.1:1", "", "", true, true},
		{"direct downgrade without Origin", "https://public.test", "192.0.2.1:1", "", "", false, false},
		{"direct downgrade with HTTPS Origin", "https://public.test", "192.0.2.1:1", "", "https://public.test", false, false},
		{"untrusted XFP", "https://public.test", "192.0.2.1:1", "https", "", false, false},
		{"trusted HTTPS", "https://public.test", "10.0.0.1:1", "https", "", false, true},
		{"trusted HTTPS with Origin", "https://public.test", "10.0.0.1:1", "https", "https://public.test", false, true},
		{"explicit HTTP deployment", "http://public.test", "192.0.2.1:1", "", "", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var valid bool
			handler := Security(SecurityConfig{TrustedProxies: trusted, PublicBaseURL: test.public})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { valid = ValidSameOrigin(r) }))
			request := httptest.NewRequest(http.MethodPost, "http://public.test/api", nil)
			request.RemoteAddr = test.remote
			if test.tls {
				request.TLS = &tls.ConnectionState{}
			}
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
