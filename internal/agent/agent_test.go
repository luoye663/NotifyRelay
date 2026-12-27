package agent

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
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
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

func TestRegistrationRotationAndLostWelcome(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := New(db, nil, nil)
	defer h.Close()
	change := func(c Change) Created {
		out, err := h.Change(ctx, c, channels.Actor{ID: "admin"})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	reg := change(Change{Action: "node", Node: Node{Name: "a", Delivery: true, GroupID: "default", Capacity: 1}})
	path := filepath.Join(t.TempDir(), "agent.token")
	if _, err = longToken(path, ""); err == nil {
		t.Fatal("missing code accepted")
	}
	load := func(code string) string {
		token, e := longToken(path, code)
		if e != nil {
			t.Fatal(e)
		}
		return token
	}
	token := load(reg.Code)
	pin := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	connect := func(bearer, proposed, spki string) bool {
		child, cancel := context.WithCancel(ctx)
		t.Cleanup(cancel)
		return h.activate(ctx, &peer{link: &link{Context: child, cancel: cancel}}, bearer, &pb.Envelope{Token: proposed, Spki: spki}) == nil
	}
	if !connect(reg.Code, token, pin) || connect(reg.Code, token, pin) {
		t.Fatal("join code must be consumed once")
	}
	if load(reg.Code) != token || load("") != token || !connect(token, token, pin) {
		t.Fatal("failed to recover after lost welcome")
	}
	if connect(token, token, base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))) {
		t.Fatal("accepted wrong public key")
	}
	next := change(Change{Action: "register", ID: reg.ID})
	newToken := load(next.Code)
	if token == newToken || !connect(next.Code, newToken, pin) || connect(token, token, pin) {
		t.Fatal("old token restored during re-enrollment")
	}
	change(Change{Action: "revoke", ID: reg.ID})
	if connect(newToken, newToken, pin) || connect(next.Code, newToken, pin) {
		t.Fatal("revoked identity was accepted")
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), next.Code) {
		t.Fatal("stored join code")
	}
}

func TestGroupCapacityAndProxyInheritance(t *testing.T) {
	h := New(nil, nil, nil)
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
	mac.Write([]byte(wire.DirectoryMessage("0123456789ABCDEFGHIJKLMNOP", "1710000000000", "")))
	if base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) != "CLejheS7UooghN5OjYNX1osrr_-SaqCRdDXbIg8yXTs" {
		t.Fatal("directory signature mismatch")
	}
}

func TestAgentWebhookProxyAndDestinationPolicy(t *testing.T) {
	got := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- r.URL.String() + " " + r.Header.Get("Authorization") + " " + string(body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer proxy.Close()
	task := &pb.Task{Provider: "generic_webhook", TimeoutMs: 2000, DeadlineMs: time.Now().Add(time.Minute).UnixMilli(), Proxy: proxy.URL,
		Secrets: map[string]string{"url": "http://127.0.0.1:1/test", "bearer_token": "test-only"},
		Config:  []byte(`{"method":"POST","content_type":"application/json","auth_type":"bearer","body_template":"{{ .Body }}","signature_type":"none","signature_header":"X-Signature","timestamp_header":"X-Timestamp","success_statuses":"200-299","follow_redirects":false,"timeout_ms":1000}`),
		Payload: []byte(`{"body":"{}"}`)}
	cache := &providerCache{}
	if r := cache.execute(t.Context(), task); r.Success || len(got) != 0 {
		t.Fatal("private destination policy ignored")
	}
	task.PrivateTargets = true
	if r := cache.execute(t.Context(), task); !r.Success || r.Status != http.StatusAccepted {
		t.Fatalf("proxy did not receive task: %v", r)
	}
	if v := <-got; v != "http://127.0.0.1:1/test Bearer test-only {}" {
		t.Fatal(v)
	}
}
