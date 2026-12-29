package wire

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/luoye663/NotifyRelay/internal/push/pb"
)

// Credential 是联调工具保存在本地的设备凭证，不经 TCP 传输。
type Credential struct {
	Address    string `json:"address,omitempty"`
	WSSURL     string `json:"wss_url,omitempty"`
	InnerTLS   bool   `json:"inner_tls,omitempty"`
	Mode       string `json:"mode,omitempty"`
	DeviceID   string `json:"device_id"`
	Key        []byte `json:"key"`
	ServerSPKI string `json:"server_spki_sha256"`
}

type Client struct {
	net.Conn
	In, Out Stream
	Config  *pb.Config
	Trace   string
}

// TraceID 让两端可以核对同一次握手，不在诊断日志中保存设备 ID 或完整随机数。
func TraceID(nonce []byte) string {
	sum := sha256.Sum256(nonce)
	return hex.EncodeToString(sum[:6])
}

func login(ctx context.Context, conn net.Conn, inner bool, cred Credential, pairSalt []byte, auth *pb.Auth) (*Client, error) {
	ok := false
	underlying := conn
	defer func() {
		if !ok {
			underlying.Close()
		}
	}()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return nil, err
	}
	if inner {
		secure := tls.Client(conn, PinnedTLS(cred.ServerSPKI))
		if err := secure.HandshakeContext(ctx); err != nil {
			return nil, err
		}
		conn = secure
	}
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return nil, err
	}
	c := &Client{Conn: conn}
	nonce := make([]byte, 32)
	rand.Read(nonce)
	c.Trace = TraceID(nonce)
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
