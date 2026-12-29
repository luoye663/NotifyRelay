package push

import (
	"crypto/hmac"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
)

func applyRoutes(t *testing.T, s *Service, r Routes) {
	t.Helper()
	commit, err := s.PrepareRoutes(true, r)
	if err != nil {
		t.Fatal(err)
	}
	commit(true)
}

func TestWSSPolicyAndUpdate(t *testing.T) {
	db, keys := fixture(t, 2)
	s, _ := startServer(t, db, keys)
	proxy := startWSSProxy(t, s, true)
	cred, salt := invite(t, s, "ch-0")
	cred.WSSURL = s.routes.WSSURL
	dial := func(cr wire.Credential, client *http.Client) (*wire.Client, error) {
		return wire.DialWSS(t.Context(), cr, salt, &pb.Auth{HeartbeatSeconds: 300}, client)
	}
	// 明文子协议、错误的外层信任链或源站指纹都不能消费配对码。
	if c, err := dial(cred, proxy.Client()); err == nil {
		c.Close()
		t.Fatal("allowed downgrade")
	}
	cred.InnerTLS = true
	if c, err := dial(cred, nil); err == nil {
		c.Close()
		t.Fatal("untrusted proxy")
	}
	bad := cred
	bad.ServerSPKI = encoding.EncodeToString(make([]byte, 32))
	if _, err := dial(bad, proxy.Client()); !errors.Is(err, wire.ErrIdentity) {
		t.Fatalf("pin mismatch: %v", err)
	}
	if _, err := s.UpdateCode(t.Context(), "ch-0", channels.Actor{}); !errors.Is(err, ErrState) {
		t.Fatal("unpaired update")
	}
	c, err := dial(cred, proxy.Client())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	receive(t, c, wire.SyncEnd, nil)
	if c.Config.MinSeconds != 30 || c.Config.HeartbeatSeconds != 60 || c.Config.MaxSeconds != 60 {
		t.Fatal(c.Config)
	}
	r := s.routes
	r.Mode = "wss"
	applyRoutes(t, s, r)
	if tcp, ws := s.Listening(); tcp || !ws {
		t.Fatal("unexpected listeners")
	}
	send(t, c, wire.Ping, nil)
	receive(t, c, wire.Pong, nil)
	qr, err := s.Pair(t.Context(), "ch-1", channels.Actor{})
	raw, _ := json.Marshal(qr)
	if err != nil || qr.Version != 3 || qr.WSSURL != cred.WSSURL || strings.Contains(string(raw), "address") {
		t.Fatal("WSS code exposes TCP")
	}
	r.InnerTLS = false
	r.MaxHeartbeat = 45
	applyRoutes(t, s, r)
	receive(t, c, wire.Disconnect, nil)
	code, err := s.UpdateCode(t.Context(), "ch-0", channels.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := encoding.DecodeString(code.Payload)
	var p routePayload
	if err != nil || json.Unmarshal(data, &p) != nil || p.DeviceID != cred.DeviceID || p.ServerSPKI != cred.ServerSPKI || p.Address != "" || p.InnerTLS || p.Expires-p.Issued != 300000 || p.Expires != code.Expires {
		t.Fatal("invalid update")
	}
	sig, _ := encoding.DecodeString(code.MAC)
	if !hmac.Equal(sig, routeMAC(cred.Key, data)) {
		t.Fatal("invalid update MAC")
	}
	salt = nil
	if c, err := dial(cred, proxy.Client()); err == nil {
		c.Close()
		t.Fatal("silently ignored inner TLS")
	}
	cred.InnerTLS = false
	c, err = dial(cred, proxy.Client())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	receive(t, c, wire.SyncEnd, nil)
	st, err := s.Status(t.Context(), "ch-0")
	if err != nil || st.Transport != "wss" || st.InnerTLS || st.Heartbeat != 45 || st.TLSVersion != "" {
		t.Fatalf("wrong status %+v %v", st, err)
	}
	send(t, c, wire.Config, &pb.Config{HeartbeatSeconds: 46})
	var refusal pb.Error
	receive(t, c, wire.Error, &refusal)
	if refusal.Code != "INVALID_FRAME" {
		t.Fatal(refusal.Code)
	}
}

func TestMixedListenersRollbackAndLimit(t *testing.T) {
	db, keys := fixture(t, 2)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	s := New(db, keys, Options{Bind: "127.0.0.1:0", WSBind: busy.Addr().String(), MaxConnections: 1}, observability.NewMetrics().Registry, slog.Default())
	t.Cleanup(s.Close)
	r := Routes{Mode: "tcp", Address: "relay.example.org:26549", WSSURL: "wss://relay.example.org/v2/push", InnerTLS: true, MaxHeartbeat: 60}
	applyRoutes(t, s, r)
	cred, salt := invite(t, s, "ch-0")
	cred.Address = s.listener.tcp.Addr().String()
	c := connect(t, cred, salt)
	defer c.Close()
	receive(t, c, wire.SyncEnd, nil)
	r.Mode = "auto"
	if _, err := s.PrepareRoutes(true, r); !errors.Is(err, ErrListen) {
		t.Fatal("expected WS conflict")
	}
	busy.Close()
	rollback, err := s.PrepareRoutes(true, r)
	if err != nil {
		t.Fatal(err)
	}
	rollback(false)
	if tcp, ws := s.Listening(); !tcp || ws {
		t.Fatal("unexpected effect of rollback")
	}
	applyRoutes(t, s, r)
	send(t, c, wire.Ping, nil)
	receive(t, c, wire.Pong, nil)
	// WS 的 HTTP 握手必须与已认证的 TCP 连接共用总名额。
	conn, err := net.DialTimeout("tcp", s.cfg.WSBind, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	io.WriteString(conn, "GET /v2/push HTTP/1.1\r\nHost: x\r\n\r\n")
	if n, err := conn.Read(make([]byte, 1)); n != 0 || err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("limit: %d %v", n, err)
	}
	r.Mode = "wss"
	applyRoutes(t, s, r)
	receive(t, c, wire.Disconnect, nil)
	stalled, err := net.DialTimeout("tcp", s.cfg.WSBind, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Close()
	io.WriteString(stalled, "GET /")
	done := make(chan struct{})
	go func() { s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown stalled")
	}
}

func TestForwardedSource(t *testing.T) {
	s := Service{cfg: Options{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/32")}}}
	req := httptest.NewRequest("GET", "/v2/push", nil)
	req.RemoteAddr = "10.0.0.2:43121"
	req.Header.Set("X-Forwarded-For", "198.51.100.1")
	if s.source(req) != "10.0.0.2" {
		t.Fatal("trusted forged header")
	}
	req.RemoteAddr = "10.0.0.1:43121"
	if s.source(req) != "198.51.100.1" {
		t.Fatal("ignored trusted proxy")
	}
	req.Header.Add("X-Forwarded-For", "203.0.113.9")
	if s.source(req) != "10.0.0.1" {
		t.Fatal("accepted duplicate header")
	}
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.9")
	if s.source(req) != "10.0.0.1" {
		t.Fatal("accepted untrusted chain")
	}
}

func TestRouteUpdateVector(t *testing.T) {
	data, err := os.ReadFile("../../testdata/push/routes-v3.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Key  string
		Data routePayload
		Code RouteUpdate
	}
	if err = json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	key, _ := encoding.DecodeString(v.Key)
	payload, err := json.Marshal(v.Data)
	if err != nil || encoding.EncodeToString(payload) != v.Code.Payload || encoding.EncodeToString(routeMAC(key, payload)) != v.Code.MAC {
		t.Fatal("route update incompatible with Android")
	}
}

func TestExtensionOrigins(t *testing.T) {
	db, keys := fixture(t, 1)
	s, _ := startServer(t, db, keys)
	proxy := startWSSProxy(t, s, true)
	chrome := "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	firefox := "moz-extension://ab12cd34-1234-5678-9abc-0123456789ab"
	for _, tc := range []struct {
		origins []string
		allow   bool
	}{
		{nil, true}, {[]string{chrome}, true}, {[]string{firefox}, true},
		{[]string{chrome, "https://evil.example"}, false},
		{[]string{"https://evil.example"}, false}, {[]string{"null"}, false},
		{[]string{chrome + ".example"}, false}, {[]string{firefox + "/fake"}, false},
		{[]string{"chrome-extension://test"}, false},
	} {
		ws, res, err := websocket.Dial(t.Context(), s.routes.WSSURL, &websocket.DialOptions{
			HTTPClient: proxy.Client(), HTTPHeader: http.Header{"Origin": tc.origins}, Subprotocols: []string{"nrp2.tls"}})
		if err == nil {
			ws.CloseNow()
		}
		if (err == nil) != tc.allow || (!tc.allow && (res == nil || res.StatusCode != http.StatusForbidden)) {
			t.Errorf("origin %q: %v, response %v", tc.origins, err, res)
		}
	}
}
