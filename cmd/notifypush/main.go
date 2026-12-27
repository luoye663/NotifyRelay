// Command notifypush is an NRP/2 interoperability tool. It prints each push as JSON.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
)

type state struct {
	MasterURL string `json:"master_url,omitempty"`
	wire.Credential
	Salt []byte `json:"pairing_salt,omitempty"`
}

type options struct {
	agentID     string
	transport   string
	read, noAck bool
	count       int
}

func main() {
	var opts options
	pair := flag.Bool("pair", false, "read one pairing JSON object from stdin, save credential to a new state file")
	flag.StringVar(&opts.agentID, "agent", "", "select an authorized Agent ID for V4 pairings")
	flag.StringVar(&opts.transport, "transport", "", "select tcp or wss for automatic mode (default tcp)")
	flag.BoolVar(&opts.read, "read", false, "also mark each received notification read")
	flag.BoolVar(&opts.noAck, "no-ack", false, "simulate loss of acknowledgement")
	flag.IntVar(&opts.count, "count", 0, "stop after this many messages per device (0 = listen)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "notifypush [flags] STATE_FILE [STATE_FILE ...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 || (*pair && flag.NArg() != 1) || (opts.read && opts.noAck) || opts.count < 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	errs := make(chan error, flag.NArg())
	var wg sync.WaitGroup
	for i, path := range flag.Args() {
		if i > 0 && i%40 == 0 {
			time.Sleep(time.Second)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := run(ctx, path, *pair, opts); err != nil && ctx.Err() == nil {
				errs <- fmt.Errorf("%s: %w", path, err)
				cancel()
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// 同时检查编码长度与末尾填充位，避免同一公钥指纹出现多种文本表示。
func decode32(s string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return b, len(s) == 43 && err == nil && len(b) == 32
}

func run(ctx context.Context, path string, pair bool, opts options) error {
	var st state
	if pair {
		var qr struct {
			MasterURL    string `json:"master_url"`
			MaxHeartbeat int    `json:"max_heartbeat"`
			Version      int    `json:"version"`
			Device       string `json:"device_id"`
			Mode         string `json:"mode"`
			WSSURL       string `json:"wss_url"`
			InnerTLS     *bool  `json:"inner_tls"`
			Address      string `json:"address"`
			Secret       string `json:"secret"`
			ServerSPKI   string `json:"server_spki_sha256"`
			Expires      int64  `json:"expires_at"`
		}
		if err := json.NewDecoder(io.LimitReader(os.Stdin, 4096)).Decode(&qr); err != nil {
			return err
		}
		seed, seedOK := decode32(qr.Secret)
		_, pinOK := decode32(qr.ServerSPKI)
		if qr.Version == 2 {
			inner := true
			qr.Mode, qr.WSSURL, qr.InnerTLS, qr.MaxHeartbeat = "tcp", "", &inner, 1200
		}
		if !seedOK || len(qr.Device) != 26 || qr.Expires <= time.Now().UnixMilli() {
			return errors.New("invalid or expired pairing")
		}
		if qr.Version == 4 {
			if qr.MasterURL == "" {
				return errors.New("missing master URL")
			}
			st.MasterURL = qr.MasterURL
		} else {
			if !pinOK || !seedOK || (qr.Version != 2 && qr.Version != 3) || qr.InnerTLS == nil ||
				qr.MaxHeartbeat < 30 || qr.MaxHeartbeat > 1200 ||
				(qr.Mode == "tcp" && (!*qr.InnerTLS || qr.WSSURL != "")) || (qr.Mode == "wss" && qr.Address != "") ||
				(qr.Mode != "auto" && qr.Mode != "wss" && qr.Mode != "tcp") ||
				(qr.Mode != "wss" && !config.ValidPushAddress(qr.Address, true)) ||
				(qr.Mode != "tcp" && !config.ValidWSSURL(qr.WSSURL)) || len(qr.Device) != 26 || qr.Expires <= time.Now().UnixMilli() {
				return errors.New("invalid or expired pairing")
			}
		}
		st.Salt = make([]byte, 32)
		rand.Read(st.Salt)
		if qr.InnerTLS == nil {
			qr.InnerTLS = new(bool)
		}
		st.Credential = wire.Credential{Mode: qr.Mode, WSSURL: qr.WSSURL, InnerTLS: *qr.InnerTLS, ServerSPKI: qr.ServerSPKI, Address: qr.Address, DeviceID: qr.Device, Key: wire.DeviceKey(seed, st.Salt)}
	} else {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if json.Unmarshal(data, &st) != nil || len(st.Key) != 32 {
			return errors.New("invalid state file")
		}
		if _, ok := decode32(st.ServerSPKI); !ok {
			return errors.New("missing or invalid server fingerprint, pair again with an NRP/2 code")
		}
	}
	if st.MasterURL != "" {
		nodes, err := wire.Nodes(ctx, http.DefaultClient, st.MasterURL, st.DeviceID, st.Key, st.Salt)
		if err != nil {
			return err
		}
		var selected *wire.Node
		for i := range nodes {
			n := &nodes[i]
			if !n.Online || opts.agentID != "" && opts.agentID != n.ID {
				continue
			}
			if selected == nil || n.Priority < selected.Priority || n.Priority == selected.Priority && n.RTT < selected.RTT {
				selected = n
			}
		}
		if selected == nil {
			return errors.New("no matching online push agent")
		}
		if _, ok := decode32(selected.ServerSPKI); !ok || (!selected.InnerTLS && selected.WSSURL == "") {
			return wire.ErrIdentity
		}
		st.Mode, st.Address, st.WSSURL, st.ServerSPKI, st.InnerTLS = selected.Mode, selected.Address, selected.WSSURL, selected.ServerSPKI, selected.InnerTLS
		fmt.Fprintln(os.Stderr, "agent", selected.ID, selected.Name)
	} else if opts.agentID != "" {
		return errors.New("-agent requires V4 pairing")
	}
	if opts.transport != "" && (st.Mode != "auto" || (opts.transport != "tcp" && opts.transport != "wss")) {
		return errors.New("-transport requires auto mode and tcp or wss")
	}
	if pair {
		// 在发送 AUTH 之前持久化，服务端提交后即使认证响应丢失也可重连。
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if err = errors.Join(json.NewEncoder(f).Encode(st), f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	if opts.transport != "" {
		st.Mode = opts.transport
	}
	if st.Mode == "wss" && !st.InnerTLS {
		fmt.Fprintln(os.Stderr, "warning: WSS proxy can read and modify messages")
	}
	auth := &pb.Auth{Name: "notifypush", Os: "Go", Version: "2", Network: "wifi"}
	var salt []byte
	if pair {
		salt = st.Salt
	}
	client, err := wire.Dial(ctx, st.Credential, salt, auth)
	if err != nil && !errors.Is(err, wire.ErrIdentity) && !pair && len(st.Salt) == 32 {
		// 上一次配对可能在原子消费前中断。只使用原先保存在本机的密钥和盐重试。
		client, err = wire.Dial(ctx, st.Credential, st.Salt, auth)
	}
	if err != nil {
		return err
	}
	defer client.Close()
	fmt.Fprintln(os.Stderr, "connected", path)
	return listen(ctx, client, opts)
}

func listen(ctx context.Context, c *wire.Client, opts options) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan wire.Frame, 8)
	errs := make(chan error, 1)
	go func() {
		defer close(events)
		for {
			frame, err := c.In.Read(c, wire.MaxBody)
			if err != nil {
				errs <- err
				return
			}
			select {
			case events <- frame:
			case <-ctx.Done():
				return
			}
		}
	}()
	interval := time.Duration(c.Config.HeartbeatSeconds) * time.Second
	heartbeat := time.NewTimer(interval)
	defer heartbeat.Stop()
	ping := false
	received := 0
	var last uint64
	send := func(t byte, m proto.Message) error {
		if err := c.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return err
		}
		return c.Out.Write(c, t, m)
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-heartbeat.C:
			if ping {
				return errors.New("heartbeat timed out")
			}
			if err := send(wire.Ping, nil); err != nil {
				return err
			}
			ping = true
			heartbeat.Reset(30 * time.Second)
		case frame, ok := <-events:
			if !ok {
				return <-errs
			}
			ping = false
			heartbeat.Reset(interval)
			switch frame.Type {
			case wire.Push:
				if opts.count > 0 && received >= opts.count {
					continue
				}
				var p pb.Push
				if err := proto.Unmarshal(frame.Body, &p); err != nil {
					return err
				}
				data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(&p)
				if err != nil {
					return err
				}
				if _, err = fmt.Println(string(data)); err != nil {
					return err
				}
				received++
				if opts.noAck {
					if received == opts.count {
						return nil
					}
					continue
				}
				ack := &pb.Receipt{DeliveryIds: []string{p.DeliveryId}}
				if err = send(wire.Ack, ack); err != nil {
					return err
				}
				if opts.read {
					if err = send(wire.Read, ack); err != nil {
						return err
					}
				}
				last = c.Out.Seq
			case wire.ReceiptOK:
				var receipt pb.ReceiptOk
				if err := proto.Unmarshal(frame.Body, &receipt); err != nil {
					return err
				}
				if received == opts.count && received > 0 && receipt.RequestSequence == last {
					return nil
				}
			case wire.Ping:
				if err := send(wire.Pong, nil); err != nil {
					return err
				}
			case wire.Disconnect:
				var msg pb.Disconnect
				if err := proto.Unmarshal(frame.Body, &msg); err != nil {
					return err
				}
				return fmt.Errorf("disconnected: %s", msg.Reason)
			case wire.Error:
				return errors.New("server rejected request")
			}
		}
	}
}
