package wire

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
	"testing/iotest"

	"google.golang.org/protobuf/proto"

	"github.com/luoye663/NotifyRelay/internal/push/pb"
)

// 对照向量由独立的 Python Protobuf 编码器生成，覆盖握手原始字节及两个方向的帧序号。
func TestInteroperability(t *testing.T) {
	var v struct {
		Pairing struct {
			Secret string
			Pin    string `json:"server_spki_sha256"`
		}
		Leaf      string   `json:"server_certificate_der"`
		Expired   string   `json:"expired_certificate_der"`
		DeviceKey string   `json:"device_key"`
		C2S       string   `json:"c2s_key"`
		S2C       string   `json:"s2c_key"`
		Client    []string `json:"client_frames"`
		Server    []string `json:"server_frames"`
	}
	b, err := os.ReadFile("../../../testdata/push/v2.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	// 新旧证书的指纹相同，仍须分别核对有效期。TLS 在发送 HELLO 前执行这个回调。
	for _, encoded := range []string{v.Leaf, v.Expired} {
		der, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil || Fingerprint(cert) != v.Pairing.Pin {
			t.Fatalf("bad certificate vector: %v", err)
		}
		err = clientTLS(v.Pairing.Pin).VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}})
		if (err == nil) != (encoded == v.Leaf) {
			t.Fatalf("certificate validity: %v", err)
		}
	}
	decode := func(s string) []byte {
		raw, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	first := decode(v.Client[0])[HeaderSize:]
	second := decode(v.Server[0])[HeaderSize:]
	var hello pb.Hello
	if err = proto.Unmarshal(first, &hello); err != nil {
		t.Fatal(err)
	}
	seed, err := base64.RawURLEncoding.DecodeString(v.Pairing.Secret)
	if err != nil {
		t.Fatal(err)
	}
	device := DeviceKey(seed, hello.PairingSalt)
	up, down := Keys(device, first, second)
	if !bytes.Equal(device, decode(v.DeviceKey)) || !bytes.Equal(up, decode(v.C2S)) || !bytes.Equal(down, decode(v.S2C)) {
		t.Fatal("key derivation mismatch")
	}
	for _, tc := range []struct {
		frames []string
		key    []byte
		types  []byte
	}{
		{v.Client, up, []byte{Hello, Auth, Ack, Read, Ping}},
		{v.Server, down, []byte{Challenge, AuthOK, Push, SyncEnd, ReceiptOK, ReceiptOK, Pong}},
	} {
		var in, out Stream
		raw := bytes.NewBuffer(nil)
		for _, s := range tc.frames {
			raw.Write(decode(s))
		}
		for i, typ := range tc.types {
			if i == 1 {
				in.Key, out.Key = tc.key, tc.key
			}
			f, err := in.Read(iotest.OneByteReader(raw), MaxBody)
			if err != nil || f.Type != typ {
				t.Fatalf("frame %d: %v", typ, err)
			}
			if typ == Push {
				var msg pb.Push
				if proto.Unmarshal(f.Body, &msg) != nil || msg.Title != "告警" || msg.Sequence != 42 || msg.Action.Kind != pb.Action_URL {
					t.Fatal("unexpected payload")
				}
			}
			var encoded bytes.Buffer
			if err = out.WriteBytes(&encoded, typ, f.Body); err != nil || !bytes.Equal(encoded.Bytes(), decode(tc.frames[i])) {
				t.Fatalf("frame encoding mismatch: %v", err)
			}
		}
		if raw.Len() != 0 {
			t.Fatalf("trailing bytes: %d", raw.Len())
		}
	}
}

func TestFrameBoundariesAndReplay(t *testing.T) {
	sender := Stream{Seq: 1, Key: make([]byte, 32)}
	reader := sender
	var b bytes.Buffer
	if err := sender.Write(&b, Auth, &pb.Auth{Name: "device"}); err != nil {
		t.Fatal(err)
	}
	raw := b.Bytes()
	for i := range raw {
		r := reader
		if _, err := r.Read(bytes.NewReader(raw[:i]), ControlMax); !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			t.Fatalf("truncated at %d: %v", i, err)
		}
		bad := bytes.Clone(raw)
		bad[i] ^= 128
		if _, err := r.Read(bytes.NewReader(bad), ControlMax); err == nil || r.Seq != 1 {
			t.Fatalf("invalid frame accepted at %d", i)
		}
	}
	if _, err := reader.Read(bytes.NewReader(raw), ControlMax); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Read(bytes.NewReader(raw), ControlMax); !errors.Is(err, ErrFrame) {
		t.Fatal("accepted replay")
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte("NR\x02\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01"))
	f.Add([]byte("NR\x02\x08"))
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, s := range []Stream{{}, {Seq: 1, Key: make([]byte, 32)}, {Seq: 2}} {
			initial := s.Seq
			frame, err := s.Read(bytes.NewReader(b), ControlMax)
			if err == nil && (frame.Seq != initial+1 || len(frame.Body) > ControlMax) {
				t.Fatal("accepted invalid frame")
			}
		}
	})
}
