package outbound

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type fixedResolver struct{ addresses []netip.Addr }

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r.addresses, nil
}

type sequenceResolver struct {
	mu      sync.Mutex
	answers [][]netip.Addr
}

func (r *sequenceResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	answer := r.answers[0]
	if len(r.answers) > 1 {
		r.answers = r.answers[1:]
	}
	return answer, nil
}

func TestPolicyRejectsAnyUnsafeDNSAnswer(t *testing.T) {
	policy := Policy{Resolver: fixedResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("127.0.0.1")}}}
	if err := policy.ValidateURL(context.Background(), mustURL(t, "https://mixed.example/hook")); err == nil {
		t.Fatal("mixed public/private DNS answer was accepted")
	}
	privatePolicy := Policy{AllowPrivate: true, Resolver: fixedResolver{addresses: []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("169.254.169.254")}}}
	if err := privatePolicy.ValidateURL(context.Background(), mustURL(t, "https://mixed-private.example/hook")); err == nil {
		t.Fatal("private switch accepted a DNS answer containing metadata IP")
	}
	for _, target := range []string{"http://[::1]/", "http://169.254.169.254/latest/meta-data", "http://100.100.100.200/", "ftp://example.com/file", "https://user:pass@example.com/", "http://2130706433/", "http://0177.0.0.1/", "http://0x7f000001/", "http://127.1/", "http://[fe80::1%25eth0]/", "http://example.com:0/", "http://example.com:99999/", "http://example.com/path#fragment"} {
		if err := (Policy{}).ValidateURL(context.Background(), mustURL(t, target)); err == nil {
			t.Fatalf("unsafe target accepted: %s", target)
		}
	}
}

func TestPolicyNormalizesLocalhostAndTrailingDot(t *testing.T) {
	resolver := fixedResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}
	for _, host := range []string{"localhost", "LOCALHOST.", "service.localhost."} {
		target := mustURL(t, "http://"+host+"/hook")
		if err := (Policy{Resolver: resolver}).ValidateURL(context.Background(), target); err == nil {
			t.Fatalf("localhost alias %q bypassed strict policy", host)
		}
		if err := (Policy{AllowPrivate: true, Resolver: resolver}).ValidateURL(context.Background(), target); err != nil {
			t.Fatalf("explicit private policy rejected localhost alias %q: %v", host, err)
		}
	}
}

func TestPolicyRejectsNonCanonicalDNSHosts(t *testing.T) {
	resolver := fixedResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}
	invalid := []string{
		"http://例子.测试/hook", "http://under_score.example/hook", "http://-leading.example/hook", "http://trailing-.example/hook",
		"http://double..example/hook", "http://" + strings.Repeat("a", 64) + ".example/hook", "http://" + strings.Repeat("a.", 126) + "example/hook",
	}
	for _, raw := range invalid {
		if err := (Policy{Resolver: resolver}).ValidateURL(context.Background(), mustURL(t, raw)); err == nil {
			t.Fatalf("non-canonical host accepted: %s", raw)
		}
	}
	escaped := &url.URL{Scheme: "http", Host: "example%2ecom", Path: "/hook"}
	if err := (Policy{Resolver: resolver}).ValidateURL(context.Background(), escaped); err == nil {
		t.Fatal("escaped host was accepted")
	}
	for _, raw := range []string{"http://EXAMPLE.com./hook", "http://xn--fsqu00a.xn--0zwm56d/hook"} {
		if err := (Policy{Resolver: resolver}).ValidateURL(context.Background(), mustURL(t, raw)); err != nil {
			t.Fatalf("canonical ASCII host rejected: %s: %v", raw, err)
		}
	}
}

func TestDialRevalidatesDNSAgainstRebinding(t *testing.T) {
	resolver := &sequenceResolver{answers: [][]netip.Addr{{netip.MustParseAddr("93.184.216.34")}, {netip.MustParseAddr("169.254.169.254")}}}
	policy := Policy{Resolver: resolver}
	if err := policy.ValidateURL(context.Background(), mustURL(t, "https://rebind.example/hook")); err != nil {
		t.Fatalf("initial public validation failed: %v", err)
	}
	dial := policy.dialContext(&net.Dialer{Timeout: time.Millisecond})
	if _, err := dial(context.Background(), "tcp", "rebind.example:443"); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("private rebound answer reached dial: %v", err)
	}
}

func TestPolicyPrivateSwitchAddressTable(t *testing.T) {
	tests := []struct {
		address             string
		strict, withPrivate bool
	}{
		{"93.184.216.34", true, true},
		{"127.0.0.1", false, true},
		{"::1", false, true},
		{"10.0.0.1", false, true},
		{"172.16.0.1", false, true},
		{"192.168.1.1", false, true},
		{"fd00::1", false, true},
		{"0.0.0.0", false, false},
		{"0.0.0.1", false, false},
		{"::", false, false},
		{"224.0.0.1", false, false},
		{"ff02::1", false, false},
		{"169.254.169.254", false, false},
		{"fe80::1", false, false},
		{"100.100.100.200", false, false},
		{"168.63.129.16", false, false},
		{"100.64.0.1", false, false},
		{"192.0.2.1", false, false},
		{"198.18.0.1", false, false},
		{"2001:db8::1", false, false},
		{"64:ff9b::a9fe:a9fe", false, false},
		{"64:ff9b:1::1", false, false},
		{"fec0::1", false, false},
		{"3fff::1", false, false},
		{"5f00::1", false, false},
		{"fd00:ec2::254", false, false},
	}
	if (Policy{AllowPrivate: true}).allowed(netip.Addr{}) {
		t.Fatal("invalid address was accepted")
	}
	for _, test := range tests {
		t.Run(test.address, func(t *testing.T) {
			address := netip.MustParseAddr(test.address)
			if got := (Policy{}).allowed(address); got != test.strict {
				t.Fatalf("strict allowed=%v want=%v", got, test.strict)
			}
			if got := (Policy{AllowPrivate: true}).allowed(address); got != test.withPrivate {
				t.Fatalf("private allowed=%v want=%v", got, test.withPrivate)
			}
		})
	}
}

func TestRetryAfterBoundsAndExcerptUTF8(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	if got := ParseRetryAfter("999999999999", now); got != MaxRetryAfter {
		t.Fatalf("large Retry-After=%v", got)
	}
	if got := ParseRetryAfter("-1", now); got != 0 {
		t.Fatalf("negative Retry-After=%v", got)
	}
	excerpt := RedactExcerpt([]byte("token-secret "+string([]byte{0xe7, 0x95})), "token-secret")
	if excerpt != "[REDACTED] " {
		t.Fatalf("excerpt=%q", excerpt)
	}
	if expanded := RedactExcerpt([]byte(strings.Repeat("x", MaxExcerptBytes)), "x"); len(expanded) > MaxExcerptBytes {
		t.Fatalf("expanded excerpt length=%d", len(expanded))
	}
}

func TestPolicyTransportUsesHTTPProxy(t *testing.T) {
	requests := make(chan *http.Request, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	proxyURL := mustURL(t, proxy.URL)
	request, err := http.NewRequest(http.MethodPost, "http://notification.example/deliver", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := (Policy{ProxyURL: proxyURL}).Transport().RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status=%d", response.StatusCode)
	}
	select {
	case received := <-requests:
		if received.URL.String() != "http://notification.example/deliver" {
			t.Fatalf("proxy target=%q", received.URL)
		}
	case <-time.After(time.Second):
		t.Fatal("proxy did not receive request")
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	value, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
