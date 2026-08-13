package middleware

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

const (
	maxForwardedBytes     = 1024
	maxForwardedHops      = 16
	contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; connect-src 'self'; script-src 'self' https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'"
)

type SecurityConfig struct {
	TrustedProxies []netip.Prefix
	PublicBaseURL  string
}

type RequestSecurity struct {
	ClientIP     string
	Scheme       string
	Host         string
	valid        bool
	publicScheme string
	publicHost   string
}

type requestSecurityKey struct{}

func Security(config SecurityConfig) func(http.Handler) http.Handler {
	publicScheme, publicHost := "", ""
	if config.PublicBaseURL != "" {
		parsed, _ := url.Parse(config.PublicBaseURL)
		publicScheme = strings.ToLower(parsed.Scheme)
		publicHost = canonicalAuthority(parsed.Host, publicScheme)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			security := resolveRequest(r, config.TrustedProxies)
			if publicHost != "" {
				security.publicScheme, security.publicHost = publicScheme, publicHost
			}
			ctx := context.WithValue(r.Context(), requestSecurityKey{}, security)
			setSecurityHeaders(w.Header())
			if security.Scheme == "https" {
				w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func setSecurityHeaders(header http.Header) {
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	header.Set("Content-Security-Policy", contentSecurityPolicy)
}

func RequestSecurityFromContext(ctx context.Context) RequestSecurity {
	value, _ := ctx.Value(requestSecurityKey{}).(RequestSecurity)
	return value
}

func ClientIP(r *http.Request) string { return RequestSecurityFromContext(r.Context()).ClientIP }
func IsHTTPS(r *http.Request) bool    { return RequestSecurityFromContext(r.Context()).Scheme == "https" }

func RequestHostname(r *http.Request) string {
	host := RequestSecurityFromContext(r.Context()).Host
	if parsed, err := url.Parse("http://" + host); err == nil {
		return strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	}
	return ""
}

func ValidSameOrigin(r *http.Request) bool {
	security := RequestSecurityFromContext(r.Context())
	if !security.valid || security.Host == "" {
		return false
	}
	if canonicalAuthority(r.Host, security.Scheme) != security.Host {
		return false
	}
	expectedScheme, expectedHost := security.Scheme, security.Host
	if security.publicHost != "" {
		expectedScheme, expectedHost = security.publicScheme, security.publicHost
		if security.Scheme != expectedScheme || canonicalAuthority(r.Host, expectedScheme) != expectedHost {
			return false
		}
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return !strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site")
	}
	if len(origins) != 1 || strings.Contains(origins[0], ",") {
		return false
	}
	origin, err := url.Parse(origins[0])
	if err != nil || origin.User != nil || origin.Opaque != "" || origin.Host == "" || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" || (origin.Scheme != "http" && origin.Scheme != "https") {
		return false
	}
	return strings.EqualFold(origin.Scheme, expectedScheme) && canonicalAuthority(origin.Host, origin.Scheme) == expectedHost
}

func resolveRequest(r *http.Request, trusted []netip.Prefix) RequestSecurity {
	remote, ok := parseRemote(r.RemoteAddr)
	if !ok {
		return RequestSecurity{}
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	result := RequestSecurity{ClientIP: remote.String(), Scheme: scheme, valid: true}
	if !contains(trusted, remote) {
		result.Host = canonicalAuthority(r.Host, result.Scheme)
		result.valid = result.Host != ""
		return result
	}
	if forwarded, valid := forwardedClient(r.Header.Values("X-Forwarded-For"), remote, trusted); valid {
		result.ClientIP = forwarded.String()
	} else if len(r.Header.Values("X-Forwarded-For")) != 0 {
		result.Host = canonicalAuthority(r.Host, result.Scheme)
		result.valid = result.Host != ""
		return result
	}
	if proto, valid := forwardedProto(r.Header.Values("X-Forwarded-Proto")); valid {
		result.Scheme = proto
	} else if len(r.Header.Values("X-Forwarded-Proto")) != 0 {
		result.Host = canonicalAuthority(r.Host, result.Scheme)
		result.valid = result.Host != ""
		return result
	}
	result.Host = canonicalAuthority(r.Host, result.Scheme)
	result.valid = result.Host != ""
	return result
}

func forwardedClient(values []string, remote netip.Addr, trusted []netip.Prefix) (netip.Addr, bool) {
	if len(values) == 0 {
		return remote, true
	}
	if len(values) != 1 || len(values[0]) > maxForwardedBytes {
		return remote, false
	}
	parts := strings.Split(values[0], ",")
	if len(parts) == 0 || len(parts) > maxForwardedHops {
		return remote, false
	}
	current := remote
	for index := len(parts) - 1; index >= 0; index-- {
		if !contains(trusted, current) {
			return current, true
		}
		candidate, err := netip.ParseAddr(strings.TrimSpace(parts[index]))
		if err != nil || candidate.Zone() != "" {
			return remote, false
		}
		current = candidate.Unmap()
	}
	return current, true
}

func forwardedProto(values []string) (string, bool) {
	if len(values) == 0 {
		return "", false
	}
	if len(values) != 1 || strings.Contains(values[0], ",") {
		return "", false
	}
	value := strings.ToLower(strings.TrimSpace(values[0]))
	return value, value == "http" || value == "https"
}

func parseRemote(value string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(value)
	if err != nil {
		host = value
	}
	address, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return address.Unmap(), err == nil && address.Zone() == ""
}

func contains(prefixes []netip.Prefix, address netip.Addr) bool {
	address = address.Unmap()
	for _, prefix := range prefixes {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

func canonicalAuthority(authority, scheme string) string {
	if authority == "" || strings.ContainsAny(authority, "\x00\r\n\t /@") {
		return ""
	}
	host, port := authority, ""
	if strings.HasPrefix(authority, "[") || strings.Count(authority, ":") == 1 {
		var err error
		host, port, err = net.SplitHostPort(authority)
		if err != nil {
			return ""
		}
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return ""
	}
	if address, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		host = address.Unmap().String()
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	} else if !validDNSHost(host) {
		return ""
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return ""
		}
		if (scheme == "http" && n == 80) || (scheme == "https" && n == 443) {
			port = ""
		}
	}
	if port != "" {
		return host + ":" + port
	}
	return host
}

func validDNSHost(host string) bool {
	if len(host) > 253 || strings.Contains(host, ":") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) < 1 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if !((char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '-') {
				return false
			}
		}
	}
	return true
}
