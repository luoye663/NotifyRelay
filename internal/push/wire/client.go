package wire

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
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
}

func Dial(ctx context.Context, cred Credential, pairSalt []byte, auth *pb.Auth) (*Client, error) {
	if cred.Mode == "wss" {
		return DialWSS(ctx, cred, pairSalt, auth, nil)
	}
	d := net.Dialer{Timeout: 5 * time.Second, KeepAlive: -1}
	conn, err := d.DialContext(ctx, "tcp", cred.Address)
	if err != nil {
		return nil, err
	}
	return login(ctx, conn, true, cred, pairSalt, auth)
}

// DialWSS 的外层由标准 HTTPS 校验证书和域名，内层独立核验配对公钥。
func DialWSS(ctx context.Context, cred Credential, pairSalt []byte, auth *pb.Auth, client *http.Client) (*Client, error) {
	if client == nil {
		client = &http.Client{}
	}
	cfg := *client
	cfg.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	protocol := Subprotocol(cred.InnerTLS)
	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if !strings.HasPrefix(cred.WSSURL, "wss://") {
		return nil, ErrFrame
	}
	ws, _, err := websocket.Dial(dial, cred.WSSURL, &websocket.DialOptions{HTTPClient: &cfg, Subprotocols: []string{protocol}, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return nil, err
	}
	if ws.Subprotocol() != protocol {
		ws.CloseNow()
		return nil, ErrFrame
	}
	return login(ctx, WebSocketStream(ws), cred.InnerTLS, cred, pairSalt, auth)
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
		secure := tls.Client(conn, clientTLS(cred.ServerSPKI))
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
