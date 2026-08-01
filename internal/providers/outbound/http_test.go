package outbound

import (
	"context"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

type fixedResolver struct{ addresses []netip.Addr }

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r.addresses, nil
}

func TestPolicyRejectsAnyUnsafeDNSAnswer(t *testing.T) {
	policy := Policy{Resolver: fixedResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("127.0.0.1")}}}
	if err := policy.ValidateURL(context.Background(), mustURL(t, "https://mixed.example/hook")); err == nil {
		t.Fatal("mixed public/private DNS answer was accepted")
	}
	for _, target := range []string{"http://[::1]/", "http://169.254.169.254/latest/meta-data", "http://100.100.100.200/", "ftp://example.com/file", "https://user:pass@example.com/"} {
		if err := (Policy{}).ValidateURL(context.Background(), mustURL(t, target)); err == nil {
			t.Fatalf("unsafe target accepted: %s", target)
		}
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

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	value, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
