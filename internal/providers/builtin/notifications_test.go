package builtin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
)

type fixedResolver struct{ ip string }

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(r.ip)}, nil
}

func TestWxPusherPublicProxy(t *testing.T) {
	var connects atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "wxpusher.zjiecode.com:443" {
			t.Errorf("unexpected proxy request: %s %s", r.Method, r.Host)
		}
		connects.Add(1)
		// 收到 CONNECT 即可验证代理选择，拒绝建立隧道，避免访问真实服务。
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{"1.1.1.1", "127.0.0.1"} {
		public := outbound.Policy{Resolver: fixedResolver{ip}, ProxyURL: proxyURL}
		selfHosted := outbound.Policy{Resolver: fixedResolver{ip}, ProxyURL: proxyURL, AllowPrivate: true}
		for _, p := range notificationProviders(public, selfHosted) {
			if p.Type() != "wxpusher" {
				continue
			}
			result := p.Send(t.Context(), map[string]any{"spt": "SPT_private-key"}, providers.RenderedPayload{Value: map[string]any{"content": "test"}})
			if ip == "127.0.0.1" && result.ProviderCode != "TARGET_NOT_ALLOWED" {
				t.Fatalf("unexpected private target result: %+v", result)
			}
		}
	}
	if connects.Load() != 1 {
		t.Fatalf("proxy CONNECT count = %d, want 1", connects.Load())
	}
}
