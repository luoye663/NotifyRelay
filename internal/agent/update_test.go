package agent

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/update"
)

func TestUpdateCommandBoundToNodeSessionAndSequence(t *testing.T) {
	pub, k, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	id := identity{Node: "a", Master: pub, Key: k}
	l := link{Context: t.Context(), challenge: nonce()}
	c := command{Target: "v2.0.0", Action: "download", Node: "a", Expires: time.Now().Add(time.Minute).Unix(), Sequence: 2}
	var seq uint64
	valid := l.signedUpdate(k, pb.Envelope_UPDATE_COMMAND, c)
	other := link{challenge: nonce()}
	if other.verifyUpdate(pub, valid, &command{}) {
		t.Fatal("replayed on another connection")
	}
	for _, change := range []func(*command){
		func(v *command) { v.Expires = 0 }, func(v *command) { v.Node = "b" }, func(v *command) { v.Target = "v3.0.0" },
	} {
		bad := c
		change(&bad)
		frame := l.signedUpdate(k, pb.Envelope_UPDATE_COMMAND, bad)
		if l.applyUpdate(id, frame, &seq, c.Target, nil, nil) != ErrInput {
			t.Fatal("accepted invalid request")
		}
	}
	l.control = make(chan *pb.Envelope, 1)
	manager := update.New(t.TempDir())
	if e = l.applyUpdate(id, valid, &seq, c.Target, nil, manager); e != nil {
		t.Fatal(e)
	}
	if e = l.applyUpdate(id, valid, &seq, c.Target, nil, manager); e != ErrInput {
		t.Fatal("accepted duplicate command")
	}
}
