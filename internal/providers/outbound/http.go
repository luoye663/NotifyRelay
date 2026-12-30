// Package outbound provides SSRF-safe HTTP transport helpers for providers.
package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	MaxResponseBytes = 64 << 10
	MaxExcerptBytes  = 2048
	MaxRetryAfter    = 24 * time.Hour
)

var (
	ErrRedirectLimit  = errors.New("redirect limit exceeded")
	ErrRedirectTarget = errors.New("redirect target is not allowed")
)

type Resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

type Policy struct {
	AllowPrivate bool
	Resolver     Resolver
	ProxyURL     *url.URL
}

func (p Policy) ValidateURL(ctx context.Context, target *url.URL) error {
	if ValidateURLSyntax(target) != nil {
		return errors.New("outbound URL is invalid")
	}
	addresses, err := p.lookup(ctx, target.Hostname())
	if err != nil || len(addresses) == 0 {
		return errors.New("outbound host could not be resolved")
	}
	for _, address := range addresses {
		if !p.allowed(address) {
			return errors.New("outbound target address is not allowed")
		}
	}
	return nil
}

func ValidateURLSyntax(target *url.URL) error {
	if target == nil || (target.Scheme != "http" && target.Scheme != "https") || target.Hostname() == "" || target.User != nil || target.Opaque != "" || target.Fragment != "" || strings.ContainsAny(target.String(), "\x00\r\n\t") || strings.ContainsAny(target.Path, "\x00\r\n") || invalidOutboundHost(target) {
		return errors.New("outbound URL is invalid")
	}
	return nil
}

func (p Policy) Transport() *http.Transport {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	proxy := (func(*http.Request) (*url.URL, error))(nil)
	dial := p.dialContext(dialer)
	if p.ProxyURL != nil {
		proxy = http.ProxyURL(p.ProxyURL)
		// The destination remains validated before every request and redirect.
		// The transport dial here is to the administrator-controlled proxy.
		dial = dialer.DialContext
	}
	return &http.Transport{
		Proxy:                 proxy,
		DialContext:           dial,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

func (p Policy) dialContext(dialer *net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errors.New("invalid outbound address")
		}
		addresses, err := p.lookup(ctx, host)
		if err != nil || len(addresses) == 0 {
			return nil, errors.New("outbound host could not be resolved")
		}
		for _, ip := range addresses {
			if !p.allowed(ip) {
				return nil, errors.New("outbound target address is not allowed")
			}
		}
		var lastErr error
		for _, ip := range addresses {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr != nil {
			return nil, errors.New("outbound connection failed")
		}
		return nil, errors.New("outbound connection failed")
	}
}

func (p Policy) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")}, nil
	}
	if address, err := netip.ParseAddr(host); err == nil && address.Zone() == "" {
		return []netip.Addr{address.Unmap()}, nil
	}
	resolver := p.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	addresses, err := resolver.LookupNetIP(ctx, "ip", host)
	for index := range addresses {
		addresses[index] = addresses[index].Unmap()
	}
	return addresses, err
}

// 固定网段只解析一次。每次校验和拨号仍检查当前解析出的全部地址。
var blockedNetworks = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("100.100.100.200/32"),
	netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"),
	netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2620:4f:8000::/48"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("fd00:ec2::254/128"),
}

func (p Policy) allowed(address netip.Addr) bool {
	if !address.IsValid() {
		return false
	}
	if address.IsUnspecified() || address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() || address.IsMulticast() {
		return false
	}
	for _, prefix := range blockedNetworks {
		if prefix.Contains(address) {
			return false
		}
	}
	if address.IsLoopback() || address.IsPrivate() {
		return p.AllowPrivate
	}
	return address.IsGlobalUnicast()
}

func invalidOutboundHost(target *url.URL) bool {
	host := target.Hostname()
	if strings.Contains(host, "%") || strings.TrimSpace(host) != host {
		return true
	}
	if strings.Contains(target.Host, ":") && target.Port() == "" && !strings.HasPrefix(target.Host, "[") {
		return true
	}
	if port := target.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return true
		}
	}
	normalized := strings.ToLower(strings.TrimSuffix(host, "."))
	if _, err := netip.ParseAddr(normalized); err == nil {
		return false
	}
	if normalized == "" || strings.HasPrefix(normalized, "0x") || !validDNSHost(normalized) {
		return true
	}
	allNumeric := true
	for _, part := range strings.Split(normalized, ".") {
		if part == "" {
			return true
		}
		for _, char := range part {
			if char < '0' || char > '9' {
				allNumeric = false
				break
			}
		}
	}
	return allNumeric
}

func validDNSHost(host string) bool {
	if len(host) > 253 {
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

func NewClient(policy Policy, follow bool, sensitiveHeaders map[string]bool, timeout time.Duration) *http.Client {
	return NewClientWithTransport(policy.Transport(), policy, follow, sensitiveHeaders, timeout)
}

func NewClientWithTransport(transport http.RoundTripper, policy Policy, follow bool, sensitiveHeaders map[string]bool, timeout time.Duration) *http.Client {
	client := &http.Client{Transport: transport, Timeout: timeout}
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if !follow {
			return http.ErrUseLastResponse
		}
		if len(via) > 3 {
			return ErrRedirectLimit
		}
		if err := policy.ValidateURL(request.Context(), request.URL); err != nil {
			return ErrRedirectTarget
		}
		if len(via) > 0 && !sameOrigin(via[len(via)-1].URL, request.URL) {
			for name := range sensitiveHeaders {
				request.Header.Del(name)
			}
			request.Header.Del("Authorization")
			request.Header.Del("Proxy-Authorization")
		}
		return nil
	}
	return client
}

func sameOrigin(left, right *url.URL) bool {
	return strings.EqualFold(left.Scheme, right.Scheme) && strings.EqualFold(left.Hostname(), right.Hostname()) && effectivePort(left) == effectivePort(right)
}

func effectivePort(value *url.URL) string {
	if value.Port() != "" {
		return value.Port()
	}
	if value.Scheme == "https" {
		return "443"
	}
	return "80"
}

func ParseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds > int64(MaxRetryAfter/time.Second) {
			return MaxRetryAfter
		}
		return clampRetry(time.Duration(seconds) * time.Second)
	}
	if date, err := http.ParseTime(value); err == nil {
		return clampRetry(date.Sub(now))
	}
	return 0
}

func clampRetry(value time.Duration) time.Duration {
	if value <= 0 {
		return 0
	}
	if value > MaxRetryAfter {
		return MaxRetryAfter
	}
	return value
}

func RedactExcerpt(raw []byte, secrets ...string) string {
	if len(raw) > MaxExcerptBytes {
		raw = raw[:MaxExcerptBytes]
	}
	value := strings.ToValidUTF8(string(raw), "")
	for _, secret := range secrets {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, "[REDACTED]")
		}
	}
	if len(value) > MaxExcerptBytes {
		value = strings.ToValidUTF8(value[:MaxExcerptBytes], "")
	}
	return value
}

func ReadLimited(body io.Reader) ([]byte, bool, error) {
	raw, err := io.ReadAll(io.LimitReader(body, MaxResponseBytes+1))
	if err != nil {
		return nil, false, err
	}
	if len(raw) > MaxResponseBytes {
		return raw[:MaxResponseBytes], true, nil
	}
	return raw, false, nil
}

func SafeNetworkError(ctx context.Context, cause error) (string, error) {
	if ctx.Err() != nil {
		return "TIMEOUT", errors.New("outbound request timed out or was canceled")
	}
	var networkError net.Error
	if errors.As(cause, &networkError) && networkError.Timeout() {
		return "TIMEOUT", errors.New("outbound request timed out or was canceled")
	}
	return "NETWORK_ERROR", errors.New("outbound request failed")
}

func ValidateHeaderName(name string) error {
	if name == "" || strings.ContainsAny(name, "\r\n:") {
		return errors.New("invalid header name")
	}
	for _, char := range name {
		if char <= 32 || char >= 127 || strings.ContainsRune("()<>@,;:\\[]?={}\t", char) {
			return errors.New("invalid header name")
		}
	}
	return nil
}

func Errorf(code string) error { return fmt.Errorf("provider request failed: %s", code) }
