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
	privatePolicy := Policy{AllowPrivate: true, Resolver: fixedResolver{addresses: []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("169.254.169.254")}}}
	if err := privatePolicy.ValidateURL(context.Background(), mustURL(t, "https://mixed-private.example/hook")); err == nil {
		t.Fatal("private switch accepted a DNS answer containing metadata IP")
	}
	for _, target := range []string{"http://[::1]/", "http://169.254.169.254/latest/meta-data", "http://100.100.100.200/", "ftp://example.com/file", "https://user:pass@example.com/"} {
		if err := (Policy{}).ValidateURL(context.Background(), mustURL(t, target)); err == nil {
			t.Fatalf("unsafe target accepted: %s", target)
		}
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

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	value, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
