package agent

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
	"google.golang.org/protobuf/proto"
)

func TestRegistrationRotationAndLostWelcome(t *testing.T) {
	ctx := t.Context()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	keys, _ := secrets.NewManager(make([]byte, 32))
	h, err := New(db, nil, nil, keys, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	change := func(c Change) Created {
		out, err := h.Change(ctx, c, channels.Actor{ID: "admin"})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	reg := change(Change{Action: "node", Node: Node{Name: "a", Delivery: true, GroupID: "default", Capacity: 1}})
	dir := t.TempDir()
	if _, err = loadIdentity(dir, ""); err == nil {
		t.Fatal("missing code accepted")
	}
	load := func(code string) identity {
		id, err := loadIdentity(dir, code)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := load(reg.Code)
	pin := b64.EncodeToString(make([]byte, 32))
	connect := func(id identity, enroll bool, spki string) bool {
		child, cancel := context.WithCancel(ctx)
		t.Cleanup(cancel)
		m := &pb.Envelope{Data: id.Key.PublicKey().Bytes(), Spki: spki}
		proof := nonce()
		if enroll {
			m.JoinProof = joinProof(id.JoinHash, proof)
		}
		return h.activate(ctx, &peer{local: true, link: &link{Context: child, cancel: cancel}}, id.Node, m, proof) == nil
	}
	if !connect(id, true, pin) || connect(id, true, pin) {
		t.Fatal("join code must be consumed once")
	}
	if !id.Key.Equal(load(reg.Code).Key) || !id.Key.Equal(load("").Key) || !connect(id, false, pin) {
		t.Fatal("lost welcome")
	}
	if connect(id, false, b64.EncodeToString(bytes.Repeat([]byte{1}, 32))) {
		t.Fatal("accepted changed push identity")
	}
	next := change(Change{Action: "register", ID: reg.ID})
	fresh := load(next.Code)
	if id.Key.Equal(fresh.Key) || connect(id, true, pin) || !connect(fresh, true, pin) || connect(id, false, pin) {
		t.Fatal("old identity restored")
	}
	change(Change{Action: "revoke", ID: reg.ID})
	if connect(fresh, false, pin) || connect(fresh, true, pin) {
		t.Fatal("revoked agent")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "agent.identity"))
	if strings.Contains(string(raw), strings.Split(next.Code, ".")[3]) {
		t.Fatal("stored join code")
	}
	if err := os.Chmod(filepath.Join(dir, "agent.identity"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadIdentity(dir, ""); err == nil {
		t.Fatal("insecure identity permissions accepted")
	}
	reboot, err := New(db, nil, nil, keys, nil)
	if err != nil || !reboot.signer.Equal(h.signer) {
		t.Fatal("lost pinned identity", err)
	}
}

func TestPolicyRejectsDowngradeAndReplay(t *testing.T) {
	priv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.PublicKey().Bytes()
	id := identity{Node: "a", Master: masterFingerprint(pub)}
	l := new(link)
	hello := nonce()
	p := &pb.Policy{NodeId: "a", MasterKey: pub, SelfUpdate: true, MasterVersion: "v1.2.3", InnerTls: true, ClientNonce: hello, ServerNonce: nonce()}
	raw, _ := proto.Marshal(p)
	sig, err := priv.Sign(nil, raw, &mldsa.Options{Context: protocol + "/policy"})
	if err != nil {
		t.Fatal(err)
	}
	m := &pb.Envelope{Kind: pb.Envelope_POLICY, Data: raw, Signature: sig}
	if proto.Size(m) > authFrame || proto.Size(m) <= 4096 {
		t.Fatal("policy frame limit", proto.Size(m))
	}
	wrong := id
	wrong.Master = masterFingerprint(nonce())
	if _, err := l.verifyPolicy(wrong, hello, false, m); err == nil {
		t.Fatal("untrusted master")
	}
	if _, err := l.verifyPolicy(id, hello, false, m); err != nil {
		t.Fatal(err)
	}
	if _, err := l.verifyPolicy(id, nonce(), false, m); err == nil {
		t.Fatal("replay")
	}
	if _, err := l.verifyPolicy(id, hello, true, m); err == nil {
		t.Fatal("wrong transport")
	}
	p.InnerTls = false
	m.Data, _ = proto.Marshal(p)
	if _, err := l.verifyPolicy(id, hello, false, m); err == nil {
		t.Fatal("accepted downgrade")
	}
}

func TestGroupCapacityAndProxyInheritance(t *testing.T) {
	h := &Hub{peers: map[string]*peer{}}
	h.Policy(management.Settings{UseOutboundProxy: true, OutboundProxyURL: "http://global", AllowPrivateWebhook: true})
	add := func(group string, capacity, priority int) *peer {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		p := &peer{link: &link{Context: ctx, cancel: cancel}, node: Node{ID: rand.Text(), Delivery: true, GroupID: group, Priority: priority, Capacity: capacity}, ready: true}
		h.peers[p.node.ID] = p
		return p
	}
	a, b, backup := add("hk", 2, 10), add("hk", 4, 10), add("hk", 20, 20)
	add("other", 100, 0)
	b.groupProxy = "https://group"
	b.node.Proxy = "direct"
	slots := h.Reserve("hk", 7, "", nil)
	if len(slots) != 6 || slots[0].ID() != b.node.ID || slots[1].ID() != b.node.ID || a.used != 2 || b.used != 4 || backup.used != 0 {
		t.Fatal("incorrect distribution or overflow to backup")
	}
	woke := false
	if len(h.Reserve("hk", 1, "ch", func() { woke = true })) != 0 {
		t.Fatal("overallocated")
	}
	for _, s := range slots {
		want := "http://global"
		if s.ID() == b.node.ID {
			want = ""
		}
		if v := s.(*slot); v.proxy != want || !v.private {
			t.Fatal("incorrect proxy")
		}
		s.Release()
	}
	if !woke {
		t.Fatal("channel not woken on release")
	}
	for _, step := range []struct{ node, want string }{{"", "https://group"}, {"http://node", "http://node"}} {
		b.node.Proxy = step.node
		s := h.Reserve("hk", 1, "", nil)[0]
		if s.(*slot).proxy != step.want {
			t.Fatal("proxy override ignored")
		}
		s.Release()
	}
}

func TestAndroidDirectoryProof(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(wire.DirectoryMessage("0123456789ABCDEFGHIJKLMNOP", "1710000000000", "", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")))
	if base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) != "_CE0ah3Ad8jvOjtD_zbUFIkrvHmdau04eIVOlgywUOc" {
		t.Fatal("directory signature mismatch")
	}
	if wire.DirectoryProof(key, "0123456789ABCDEFGHIJKLMNOP", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", []byte(`{"nodes":[]}`)) != "nNpVP4ayk0V4C7jOnsbQSJfzQGclkGhaHcGV1fmubzA" {
		t.Fatal("directory response signature")
	}
}

const testWebhookConfig = `{"method":"POST","content_type":"application/json","auth_type":"bearer","body_template":"{{ .Body }}","signature_type":"none","signature_header":"X-Signature","timestamp_header":"X-Timestamp","success_statuses":"200-299","follow_redirects":false,"timeout_ms":1000}`

func TestAgentWebhookProxyAndDestinationPolicy(t *testing.T) {
	got := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- r.URL.String() + " " + r.Header.Get("Authorization") + " " + string(body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer proxy.Close()
	configs := newCache(testLink(t, 8))
	update := func(generation uint64, token string) {
		t.Helper()
		config := &pb.ChannelConfig{ChannelId: "test", Version: 1, Provider: "generic_webhook",
			Secrets: map[string]string{"url": "http://127.0.0.1:1/test", "bearer_token": token},
			Config:  []byte(testWebhookConfig)}
		if !configs.update(&pb.Envelope{Kind: pb.Envelope_CHANNEL_CONFIG, Generation: generation, Channel: config}) {
			t.Fatal("configuration rejected")
		}
	}
	update(1, "test-only")
	task := &pb.Task{ChannelId: "test", ConfigVersion: 1, TimeoutMs: 2000, DeadlineMs: time.Now().Add(time.Minute).UnixMilli(),
		Proxy: proxy.URL, Payload: []byte(`{"body":"{}"}`)}
	cache := &providerCache{}
	run := func() *pb.Result { return configs.run(cache, &pb.Envelope{Task: task}) }
	if r := run(); r.Code != "TARGET_NOT_ALLOWED" || len(got) != 0 {
		t.Fatal("private destination policy ignored")
	}
	task.PrivateTargets = true
	for _, token := range []string{"test-only", "rotated"} {
		if token == "rotated" {
			// 同一版本的配置补发也必须替换已解码的凭据。
			update(2, token)
		}
		if r := run(); !r.Success || r.Status != http.StatusAccepted {
			t.Fatalf("proxy did not receive task: %v", r)
		}
		if v := <-got; v != "http://127.0.0.1:1/test Bearer "+token+" {}" {
			t.Fatal("unexpected proxy request or stale credentials")
		}
	}
	task.PrivateTargets = false
	if r := run(); r.Code != "TARGET_NOT_ALLOWED" || len(got) != 0 {
		t.Fatal("cached configuration bypassed updated destination policy")
	}
}

func TestGotifyProxyOnRemoteAndEmbeddedAgents(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.String() != "http://127.0.0.1:1/prefix/message" || r.Header.Get("X-Gotify-Key") != "private-token" {
			t.Errorf("unexpected request to %s", r.URL)
		}
		_, _ = io.WriteString(w, `{"id":125}`)
	}))
	defer proxy.Close()
	ctx := t.Context()
	const config = `{"server_url":"http://127.0.0.1:1/prefix/","priority":5,"oversize_policy":"truncate"}`
	const payload = `{"message":"ready","priority":5}`
	credentials := map[string]string{"app_token": "private-token"}
	cache := &providerCache{}
	task := &pb.Task{TimeoutMs: 2000, DeadlineMs: time.Now().Add(time.Minute).UnixMilli(), Proxy: proxy.URL, Payload: []byte(payload)}
	cfg := &sendConfig{provider: "gotify", raw: []byte(config), secrets: credentials}
	current := func() bool { return true }
	if r := cache.execute(ctx, task, cfg, current); r.Code != "TARGET_NOT_ALLOWED" {
		t.Fatalf("private target allowed: %v", r)
	}
	task.PrivateTargets = true
	if r := cache.execute(ctx, task, cfg, current); !r.Success || r.MessageId != "125" {
		t.Fatalf("remote result: %v", r)
	}

	keys, _ := secrets.NewManager(make([]byte, 32))
	h := &Hub{keys: keys, private: true, peers: map[string]*peer{}}
	defer h.Close()
	h.installEmbedded(Node{ID: embeddedID, GroupID: "g", Capacity: 1, Delivery: true, Enabled: true}, proxy.URL)
	ch := queue.Channel{ID: "self", AgentGroup: "g", Enabled: true, ConfigVersion: 1, ProviderType: "gotify", ConfigJSON: config, TimeoutMS: 2000}
	encrypted, err := keys.Encrypt(credentials, secrets.ChannelAAD(ch.ID, ch.ProviderType))
	if err != nil {
		t.Fatal(err)
	}
	ch.CipherVersion, ch.Nonce, ch.Ciphertext = encrypted.Version, encrypted.Nonce, encrypted.Ciphertext
	h.SyncChannels([]queue.Channel{ch})
	slots := h.Reserve("g", 1, ch.ID, nil)
	if len(slots) != 1 {
		t.Fatal("missing embedded slot")
	}
	defer slots[0].Release()
	result, _, known := slots[0].Send(ctx, ch, queue.ClaimedDelivery{PayloadJSON: payload, LeaseUntil: time.Now().Add(time.Minute)})
	if !known || !result.Success || result.ProviderMessageID != "125" {
		t.Fatalf("embedded result: %+v", result)
	}
}

func TestLegacyIdentityRequiresNewCode(t *testing.T) {
	dir := t.TempDir()
	node := rand.Text()
	path := filepath.Join(dir, "agent.identity")
	old, _ := json.Marshal(map[string]any{"Node": node, "Key": make([]byte, 64), "Master": nonce(), "JoinHash": nonce()})
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	push := filepath.Join(dir, "push.key")
	original := nonce()
	if err := os.WriteFile(push, original, 0600); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"", "v2." + node + "." + b64.EncodeToString(nonce()) + "." + rand.Text() + rand.Text(), "v4.invalid"} {
		if _, err := loadIdentity(dir, input); err == nil {
			t.Fatal("old identity accepted")
		}
		if raw, _ := os.ReadFile(path); !bytes.Equal(raw, old) {
			t.Fatal("changed old identity on invalid code")
		}
	}
	k, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	code := joinCode(node, k.PublicKey().Bytes(), rand.Text()+rand.Text())
	fresh, err := loadIdentity(dir, code)
	if err != nil || fresh.Node != node || fresh.Master != masterFingerprint(k.PublicKey().Bytes()) || len(code) != 126 {
		t.Fatalf("join code size %d: %v", len(code), err)
	}
	if raw, _ := os.ReadFile(push); !bytes.Equal(raw, original) {
		t.Fatal("replaced push identity")
	}
}

// 两个独立帧共用一次 TLS 写入。读下一帧后，前一帧交给工作协程的载荷仍须完好。
func TestAdjacentAgentFramesKeepPayloadAndControlPriority(t *testing.T) {
	h := &Hub{}
	if err := h.renewTLS(); err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	out := &link{secure: tls.Server(a, &tls.Config{Certificates: []tls.Certificate{*h.cert}}), control: make(chan *pb.Envelope, 1)}
	in := &link{secure: tls.Client(b, wire.PinnedTLS(wire.Fingerprint(h.cert.Leaf))), readLimit: maxFrame}
	task := &pb.Envelope{Kind: pb.Envelope_TASK, Id: "new", Task: &pb.Task{Payload: []byte("payload")}}
	ack := &pb.Envelope{Kind: pb.Envelope_RESULT_ACK, Id: "done"}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		pending, err := out.writeReady(task, ack)
		if err == nil && pending == nil {
			out.control <- &pb.Envelope{Kind: pb.Envelope_CONFIG}
			pending, err = out.writeReady(ack, task)
			if err == nil && pending != task {
				err = ErrInput
			}
		} else if err == nil {
			err = ErrInput
		}
		done <- err
	}()
	got, err := in.read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if v, err := in.read(ctx); err != nil || !proto.Equal(v, ack) {
			t.Fatalf("ack=%v err=%v", v, err)
		}
	}
	if err := <-done; err != nil || !proto.Equal(got, task) {
		t.Fatalf("task=%v err=%v", got, err)
	}
}

func TestV4InnerTLSAndCertificateRotation(t *testing.T) {
	h, o := agentPair(t)
	connect := agentHandshake(t, o)
	l := connect()
	if l.secure == nil {
		t.Fatal("missing inner TLS")
	}
	state := l.secure.ConnectionState()
	if state.Version != tls.VersionTLS13 || state.CurveID != tls.X25519MLKEM768 {
		t.Fatalf("unexpected TLS %d / %s", state.Version, state.CurveID)
	}
	pub, ok := state.PeerCertificates[0].PublicKey.(*mldsa.PublicKey)
	if !ok || pub.Parameters() != mldsa.MLDSA65() || pub.Equal(h.signer.PublicKey()) {
		t.Fatal("unexpected TLS identity")
	}
	l.cancel()
	// 模拟短期证书即将到期。重连应校验新证书且继续信任原主节点身份。
	h.mu.Lock()
	h.cert.Leaf.NotAfter = time.Now().Add(time.Hour)
	h.mu.Unlock()
	next := connect()
	if pub.Equal(next.secure.ConnectionState().PeerCertificates[0].PublicKey) {
		t.Fatal("certificate not rotated")
	}
	next.cancel()
	if err := h.Policy(management.Settings{AgentWSSInnerTLS: false}); err != nil {
		t.Fatal(err)
	}
	plain := connect()
	defer plain.cancel()
	if plain.secure != nil || plain.remoteKey == nil || !plain.remoteKey.Equal(h.signer.PublicKey()) {
		t.Fatal("disabled inner TLS must still authenticate master")
	}
}
