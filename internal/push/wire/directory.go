package wire

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const DirectoryPath = "/api/device/v1/nodes"

type Node struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Group        string `json:"group"`
	GroupID      string `json:"group_id"`
	Priority     int    `json:"priority"`
	Online       bool   `json:"online"`
	RTT          int64  `json:"rtt_ms"`
	Mode         string `json:"mode"`
	Address      string `json:"address,omitempty"`
	WSSURL       string `json:"wss_url,omitempty"`
	InnerTLS     bool   `json:"inner_tls"`
	MaxHeartbeat int    `json:"max_heartbeat"`
	ServerSPKI   string `json:"server_spki_sha256"`
}

func DirectoryMessage(device, stamp, salt, nonce string) string {
	return "NRP/2 nodes\n" + device + "\n" + stamp + "\n" + salt + "\n" + nonce
}

// 认证原始响应字节，避免不同语言重新编码 JSON 时改变字段顺序或转义。
func DirectoryProof(key []byte, id, nonce string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("NRP/2 nodes response\n" + id + "\n" + nonce + "\n"))
	mac.Write(body)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func Nodes(ctx context.Context, client *http.Client, master, id string, key, salt []byte) ([]Node, error) {
	base, err := url.Parse(master)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || base.Path != "" {
		return nil, ErrIdentity
	}
	req, err := http.NewRequestWithContext(ctx, "GET", master+DirectoryPath, nil)
	if err != nil {
		return nil, err
	}
	stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	value := base64.RawURLEncoding.EncodeToString(salt)
	mac := hmac.New(sha256.New, key)
	challenge := make([]byte, 32)
	rand.Read(challenge)
	nonce := base64.RawURLEncoding.EncodeToString(challenge)
	req.Header.Set("X-Directory-Nonce", nonce)
	mac.Write([]byte(DirectoryMessage(id, stamp, value, nonce)))
	req.Header.Set("X-Device-ID", id)
	req.Header.Set("X-Timestamp", stamp)
	req.Header.Set("X-Pairing-Salt", value)
	req.Header.Set("Authorization", "Device "+base64.RawURLEncoding.EncodeToString(mac.Sum(nil)))
	cfg := *client
	cfg.Timeout = 10 * time.Second
	cfg.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := cfg.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, ErrIdentity
	}
	var result struct {
		Nodes []Node `json:"nodes"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 || !hmac.Equal([]byte(res.Header.Get("X-Directory-Proof")), []byte(DirectoryProof(key, id, nonce, raw))) {
		return nil, ErrIdentity
	}
	err = json.Unmarshal(raw, &result)
	return result.Nodes, err
}
