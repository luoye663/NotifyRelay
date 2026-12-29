//go:build !js

package wire

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
)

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
