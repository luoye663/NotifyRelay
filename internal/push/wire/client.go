package wire

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"net"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/luoye663/NotifyRelay/internal/push/pb"
)

// Credential 是联调工具保存在本地的设备凭证，不经 TCP 传输。
type Credential struct {
	Address    string `json:"address"`
	DeviceID   string `json:"device_id"`
	Key        []byte `json:"key"`
	ServerSPKI string `json:"server_spki_sha256"`
}

type Client struct {
	net.Conn
	In, Out Stream
	Config  *pb.Config
}

func Dial(ctx context.Context, cred Credential, pairSalt []byte, auth *pb.Auth) (*Client, error) {
	d := net.Dialer{Timeout: 5 * time.Second, KeepAlive: -1}
	conn, err := d.DialContext(ctx, "tcp", cred.Address)
	if err != nil {
		return nil, err
	}
	secure := tls.Client(conn, clientTLS(cred.ServerSPKI))
	c := &Client{Conn: secure}
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	if err = conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return nil, err
	}
	if err = secure.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	conn = secure
	nonce := make([]byte, 32)
	rand.Read(nonce)
	raw, err := proto.Marshal(&pb.Hello{DeviceId: cred.DeviceID, ClientNonce: nonce, PairingSalt: pairSalt})
	if err != nil {
		return nil, err
	}
	if err = c.Out.WriteBytes(conn, Hello, raw); err != nil {
		return nil, err
	}
	f, err := c.In.Read(conn, ControlMax)
	if err != nil {
		return nil, err
	}
	var challenge pb.Challenge
	if f.Type != Challenge || proto.Unmarshal(f.Body, &challenge) != nil || len(challenge.ServerNonce) != 32 {
		return nil, ErrFrame
	}
	c.Out.Key, c.In.Key = Keys(cred.Key, raw, f.Body)
	if err = c.Out.Write(conn, Auth, auth); err != nil {
		return nil, err
	}
	f, err = c.In.Read(conn, ControlMax)
	if err != nil {
		return nil, err
	}
	var accepted pb.AuthOk
	if f.Type != AuthOK || proto.Unmarshal(f.Body, &accepted) != nil || accepted.DeviceId != cred.DeviceID || accepted.Config == nil {
		return nil, errors.New("authentication failed")
	}
	c.Config = accepted.Config
	if err = conn.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	ok = true
	return c, nil
}
