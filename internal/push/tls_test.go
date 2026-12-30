package push

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/luoye663/NotifyRelay/internal/maintenance"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
)

func TestTLSRenewAndRestore(t *testing.T) {
	db, keys := fixture(t, 1)
	s := New(db, keys, Options{}, observability.NewMetrics().Registry, slog.Default())
	// 用一张即将到期的证书启动真实监听，验证续签失败回滚及同连接热更新。
	now := time.Now()
	if err := s.loadIdentity(t.Context(), now.Add(-335*24*time.Hour+time.Minute)); err != nil {
		t.Fatal(err)
	}
	pin, until := s.TLSIdentity()
	server, stop := startServer(t, db, keys)
	cred, salt := invite(t, server, "ch-0")
	if cred.ServerSPKI != pin || len(pin) != 43 {
		t.Fatal("wrong public key in pairing")
	}
	c := connect(t, cred, salt)
	defer c.Close()
	receive(t, c, wire.SyncEnd, nil)
	if _, err := db.Write.Exec("CREATE TRIGGER fail_tls BEFORE UPDATE ON push_tls_identity BEGIN SELECT RAISE(ABORT,'full'); END"); err != nil {
		t.Fatal(err)
	}
	renewal := now.Add(2 * time.Minute)
	if err := server.loadIdentity(t.Context(), renewal); err == nil {
		t.Fatal("expected renewal failure")
	}
	if got, expires := server.TLSIdentity(); got != pin || expires != until {
		t.Fatal("published uncommitted identity")
	}
	if _, err := db.Write.Exec("DROP TRIGGER fail_tls"); err != nil {
		t.Fatal(err)
	}
	if err := server.loadIdentity(t.Context(), renewal); err != nil {
		t.Fatal(err)
	}
	if got, expires := server.TLSIdentity(); got != pin || expires <= until {
		t.Fatal("renewal changed key or did not extend certificate")
	}
	send(t, c, wire.Ping, nil)
	receive(t, c, wire.Pong, nil)
	stop()
	dir := t.TempDir()
	if err := maintenance.CreateFile(t.Context(), db, filepath.Join(dir, storage.Filename)); err != nil {
		t.Fatal(err)
	}
	restored, err := storage.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	copyServer, shutdown := startServer(t, restored, keys)
	defer shutdown()
	cred.Address = copyServer.cfg.PublicAddr
	renewed := connect(t, cred, nil)
	defer renewed.Close()
	receive(t, renewed, wire.SyncEnd, nil)
	if !bytes.Equal(copyServer.certificate.Load().Leaf.Raw, server.certificate.Load().Leaf.Raw) {
		t.Fatal("lost certificate on restore")
	}
}

func TestIdentityLoadFailsClosed(t *testing.T) {
	db, keys := fixture(t, 1)
	makeService := func(m *secrets.Manager) *Service {
		s := New(db, m, Options{Bind: "127.0.0.1:0", MaxConnections: 2}, observability.NewMetrics().Registry, slog.Default())
		t.Cleanup(s.Close)
		return s
	}
	first := makeService(keys)
	if err := first.loadIdentity(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	pin, _ := first.TLSIdentity()
	wrong, err := secrets.NewManager(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	reject := func(s *Service) {
		t.Helper()
		if start, err := s.Prepare(true, "localhost:26549"); !errors.Is(err, ErrIdentity) || start != nil || s.Enabled() {
			t.Fatalf("invalid TLS identity accepted: %v", err)
		}
	}
	reject(makeService(wrong))
	good := makeService(keys)
	if err := good.loadIdentity(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := good.TLSIdentity(); got != pin {
		t.Fatal("wrong key replaced saved identity")
	}
	for _, sql := range []string{"UPDATE push_tls_identity SET ciphertext=zeroblob(64)", "DELETE FROM push_tls_identity"} {
		if _, err := db.Write.Exec(sql); err != nil {
			t.Fatal(err)
		}
		reject(makeService(keys))
	}
}

func TestPushRequiresTLSAndPinnedIdentity(t *testing.T) {
	db, keys := fixture(t, 1)
	s, _ := startServer(t, db, keys)
	cred, salt := invite(t, s, "ch-0")
	bad := cred
	bad.ServerSPKI = strings.Repeat("A", 43)
	if _, err := wire.Dial(t.Context(), bad, salt, &pb.Auth{}); !errors.Is(err, wire.ErrIdentity) {
		t.Fatalf("pin mismatch: %v", err)
	}

	raw, err := net.DialTimeout("tcp", cred.Address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetDeadline(time.Now().Add(time.Second))
	if _, err := raw.Write([]byte("NR\x01\x01\x00\x00")); err != nil {
		t.Fatal(err)
	}
	if n, err := raw.Read(make([]byte, 1)); n != 0 || !(errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET)) {
		t.Fatalf("plaintext: %d %v", n, err)
	}

	// Android 8、9 允许的两个套件均需可用，禁止 CBC 和低版本协商。
	roots := x509.NewCertPool()
	roots.AddCert(s.certificate.Load().Leaf)
	for _, tc := range []struct {
		version, suite uint16
		allow          bool
	}{
		{tls.VersionTLS12, tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, true},
		{tls.VersionTLS12, tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384, true},
		{tls.VersionTLS12, tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA, false},
		{tls.VersionTLS11, tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA, false},
	} {
		config := &tls.Config{MinVersion: tc.version, MaxVersion: tc.version, CipherSuites: []uint16{tc.suite}, InsecureSkipVerify: true,
			VerifyConnection: func(state tls.ConnectionState) error {
				_, err := state.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots})
				return err
			}}
		probe, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", cred.Address, config)
		if probe != nil {
			probe.Close()
		}
		if (err == nil) != tc.allow {
			t.Errorf("%s %s: %v", tls.VersionName(tc.version), tls.CipherSuiteName(tc.suite), err)
		}
	}
	// 失败的尝试不能消耗配对码。
	c := connect(t, cred, salt)
	defer c.Close()
	// 收到 AUTH_OK 时服务端可能尚未标记在线。首轮 SYNC_END 在状态发布后才会发出。
	receive(t, c, wire.SyncEnd, nil)
	st, err := s.Status(t.Context(), "ch-0")
	if err != nil || !st.Online || st.TLSVersion != "TLS 1.3" {
		t.Fatalf("online=%t negotiated version %q: %v", st.Online, st.TLSVersion, err)
	}
}

func TestTLSMaxPushAndReplay(t *testing.T) {
	for _, mode := range []string{"tcp", "wss", "inner"} {
		t.Run(mode, func(t *testing.T) { testMaxPushAndReplay(t, mode) })
	}
}

func testMaxPushAndReplay(t *testing.T, mode string) {
	db, keys := fixture(t, 1)
	s, _ := startServer(t, db, keys)
	cred, salt := invite(t, s, "ch-0")
	c := connect(t, cred, salt)
	receive(t, c, wire.SyncEnd, nil)
	c.Close()
	if err := enqueue(db, "ch-0"); err != nil {
		t.Fatal(err)
	}
	if err := (storage.QueueStore{DB: db}).CompleteBatch(t.Context(), claim(t, db, "ch-0", 1)); err != nil {
		t.Fatal(err)
	}
	// 以实际元数据计算填充长度，使帧体精确达到 2 MiB 并跨越多条 TLS 记录。
	page, err := (&session{service: s, device: cred.DeviceID}).page(t.Context())
	if err != nil || len(page) != 1 {
		t.Fatalf("load push: %v", err)
	}
	msg := page[0]
	// 长度刚好 2 MiB 时 varint 会多一字节，先用略小的正文估算开销。
	padding := strings.Repeat("x", wire.MaxBody)
	msg.Body = padding[:wire.MaxBody-1024]
	msg.Body = padding[:len(msg.Body)+wire.MaxBody-proto.Size(msg)]
	// 两个后端写入相同的渲染载荷，序列号和投递时间仍由收件箱查询填充。
	payload, err := json.Marshal(&pb.Push{Title: msg.Title, Body: msg.Body, Action: msg.Action})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec("UPDATE deliveries SET rendered_payload_json=? WHERE id=?", string(payload), msg.DeliveryId); err != nil {
		t.Fatal(err)
	}
	// 先通过 TCP 激活，切换到新线路后仍需收到同一投递，并且只统计一次线路切换。
	dial := func() *wire.Client { return connect(t, cred, nil) }
	if mode != "tcp" {
		proxy := startWSSProxy(t, s, mode == "inner")
		cred.WSSURL = s.routes.WSSURL
		cred.InnerTLS = s.routes.InnerTLS
		dial = func() *wire.Client {
			c, err := wire.DialWSS(t.Context(), cred, nil, &pb.Auth{}, proxy.Client())
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
	}
	for i := 0; i < 2; i++ {
		c = dial()
		defer c.Close()
		var got pb.Push
		receive(t, c, wire.Push, &got)
		if !proto.Equal(msg, &got) || proto.Size(&got) != wire.MaxBody {
			t.Fatalf("invalid max-size push: got=%d want=%d", proto.Size(&got), proto.Size(msg))
		}
		if i == 0 {
			c.Close()
			continue
		}
		send(t, c, wire.Ack, &pb.Receipt{DeliveryIds: []string{got.DeliveryId}})
		receive(t, c, wire.SyncEnd, nil)
		receiptOK(t, c, c.Out.Seq)
	}
	if mode != "tcp" {
		st, err := s.Status(t.Context(), "ch-0")
		if err != nil || st.Transport != "wss" || st.Switches != 1 {
			t.Fatalf("unexpected status: %+v %v", st, err)
		}
	}
}

func TestAgentCertificateIdentityAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "push.key")
	var pin string
	for range 2 {
		edge, err := NewEdge(Options{}, path, nil, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		current, _ := edge.TLSIdentity()
		if current == "" || (pin != "" && current != pin) {
			t.Fatal("agent changed its public key on restart")
		}
		pin = current
		leaf := edge.certificate.Load().Leaf
		if leaf.Issuer.String() == "" || leaf.Issuer.String() != leaf.Subject.String() {
			t.Fatal("JVM clients require a non-empty issuer on the self-signed certificate")
		}
		if err = leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature); err != nil {
			t.Fatal(err)
		}
		edge.Close()
	}
}
