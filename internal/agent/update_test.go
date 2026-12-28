package agent

import (
	"crypto/mldsa"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/update"
)

func TestUpdateCommandBoundToNodeSessionAndSequence(t *testing.T) {
	k, e := mldsa.GenerateKey(mldsa.MLDSA65())
	if e != nil {
		t.Fatal(e)
	}
	pub := k.PublicKey()
	id := identity{Node: "a", Master: masterFingerprint(pub.Bytes()), Key: k}
	l := link{Context: t.Context(), challenge: nonce(), remoteKey: pub}
	c := command{Target: "v2.0.0", Action: "download", Node: "a", Expires: time.Now().Add(time.Minute).Unix(), Sequence: 2}
	var seq uint64
	valid, e := l.signedUpdate(k, pb.Envelope_UPDATE_COMMAND, c)
	if e != nil {
		t.Fatal(e)
	}
	other := link{challenge: nonce(), remoteKey: pub}
	if other.verifyUpdate(valid, &command{}) {
		t.Fatal("replayed on another connection")
	}
	valid.Kind = pb.Envelope_UPDATE_STATUS
	if l.verifyUpdate(valid, &command{}) {
		t.Fatal("signature accepted for wrong message kind")
	}
	valid.Kind = pb.Envelope_UPDATE_COMMAND
	for _, change := range []func(*command){
		func(v *command) { v.Expires = 0 }, func(v *command) { v.Node = "b" }, func(v *command) { v.Target = "v3.0.0" },
	} {
		bad := c
		change(&bad)
		frame, e := l.signedUpdate(k, pb.Envelope_UPDATE_COMMAND, bad)
		if e != nil {
			t.Fatal(e)
		}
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
