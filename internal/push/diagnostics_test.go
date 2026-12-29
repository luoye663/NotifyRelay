package push

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"google.golang.org/protobuf/proto"
)

func TestAuthenticationInterruptedBeforeProof(t *testing.T) {
	db, keys := fixture(t, 1)
	s, stop := startServer(t, db, keys)
	defer stop()
	cred, salt := invite(t, s, "ch-0")
	for _, timeout := range []bool{false, true} {
		server, client := net.Pipe()
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		result := make(chan error, 1)
		go func() { _, err := s.login(ctx, server, "tcp", true, 1200); result <- err; server.Close() }()
		var up, down wire.Stream
		nonce := make([]byte, 32)
		if err := up.Write(client, wire.Hello, &pb.Hello{DeviceId: cred.DeviceID, PairingSalt: salt, ClientNonce: nonce}); err != nil {
			t.Fatal(err)
		}
		if f, err := down.Read(client, wire.ControlMax); err != nil || f.Type != wire.Challenge {
			t.Fatal(err)
		}
		if !timeout {
			client.Close()
		}
		err := <-result
		cancel()
		client.Close()
		kind := "closed"
		if timeout {
			kind = "timeout"
		} else if !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		events := s.events.forDevice(cred.DeviceID)
		if len(events) == 0 || events[0].Stage != "auth" || events[0].Result != kind || events[0].Trace != wire.TraceID(nonce) || events[0].Verified {
			t.Fatalf("events=%+v", events)
		}
	}
	c, err := wire.Dial(t.Context(), cred, salt, &pb.Auth{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	receive(t, c, wire.SyncEnd, nil)
	events := s.events.forDevice(cred.DeviceID)
	if len(events) != 3 || !events[2].Verified || events[2].Result != "connected" {
		t.Fatal(events)
	}
}

func TestDeviceListAndOfflineHistory(t *testing.T) {
	db, keys := fixture(t, 2)
	s, stop := startServer(t, db, keys)
	cred, salt := invite(t, s, "ch-0")
	c, err := wire.Dial(t.Context(), cred, salt, &pb.Auth{Network: "wifi", Name: "Test"})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, c, wire.SyncEnd, nil)
	rows, err := s.Devices(t.Context())
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, row := range rows {
		if row.Online != (row.ChannelID == "ch-0") || len(row.Events) > 0 {
			t.Fatal(row)
		}
	}
	c.Close()
	stop()
	single, err := s.Status(t.Context(), "ch-0")
	if err != nil || single.Online || single.Connected <= 0 || single.Last < single.Connected ||
		single.Offline < single.Connected || single.LastTransport != "tcp" || single.Network != "wifi" || len(single.Events) < 2 {
		t.Fatal(single, err)
	}
}

func TestLostPairingConfirmationAcceptsOrdinaryReconnect(t *testing.T) {
	db, keys := fixture(t, 1)
	s, stop := startServer(t, db, keys)
	defer stop()
	cred, salt := invite(t, s, "ch-0")
	server, client := net.Pipe()
	defer client.Close()
	defer server.Close()
	result := make(chan error, 1)
	go func() {
		c, err := s.login(t.Context(), server, "tcp", true, 1200)
		if err == nil {
			err = c.run(t.Context())
		}
		result <- err
	}()
	var up, down wire.Stream
	hello, err := proto.Marshal(&pb.Hello{DeviceId: cred.DeviceID, PairingSalt: salt, ClientNonce: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	if err = up.WriteBytes(client, wire.Hello, hello); err != nil {
		t.Fatal(err)
	}
	challenge, err := down.Read(client, wire.ControlMax)
	if err != nil || challenge.Type != wire.Challenge {
		t.Fatal(challenge.Type, err)
	}
	up.Key, _ = wire.Keys(cred.Key, hello, challenge.Body)
	if err = up.Write(client, wire.Auth, &pb.Auth{}); err != nil {
		t.Fatal(err)
	}
	// 证明已交给服务端，在读取确认前断开。原盐不可再次消费，设备密钥必须能恢复会话。
	client.Close()
	if err = <-result; err == nil {
		t.Fatal("missing confirmation should fail")
	}
	events := s.events.forDevice(cred.DeviceID)
	if len(events) != 1 || events[0].Stage != "auth_ok" || !events[0].Verified || events[0].Result == "connected" {
		t.Fatal(events)
	}
	rejected(t, cred, salt)
	c := connect(t, cred, nil)
	defer c.Close()
	receive(t, c, wire.SyncEnd, nil)
}
