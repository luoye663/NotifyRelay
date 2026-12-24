// Package wire implements the NRP/2 framing shared by the server and diagnostic client.
package wire

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"

	"google.golang.org/protobuf/proto"
)

const (
	Hello byte = 1 + iota
	Challenge
	Auth
	AuthOK
	Ping
	Pong
	Push
	Ack
	Read
	Sync
	SyncEnd
	Config
	Disconnect
	Error
	ReceiptOK
)

const (
	HeaderSize = 18
	ControlMax = 4096
	MaxBody    = 2 << 20
)

var ErrFrame = errors.New("invalid NRP/2 frame")

// DeviceKey 在首次握手前生成并持久化。即使客户端没收到 AUTH_OK，也能用此密钥恢复连接。
func DeviceKey(seed, salt []byte) []byte {
	key, err := hkdf.Key(sha256.New, seed, salt, "NRP/2 device", 32)
	if err != nil {
		panic(err)
	} // 固定输出长度，远小于 HKDF 上限。
	return key
}

// 双方均按线上原始字节绑定握手，避免跨语言重新编码 Protobuf 影响认证。
func Keys(device, hello, challenge []byte) (c2s, s2c []byte) {
	h := sha256.New()
	for _, b := range [][]byte{hello, challenge} {
		h.Write(binary.BigEndian.AppendUint32(nil, uint32(len(b))))
		h.Write(b)
	}
	salt := h.Sum(nil)
	c2s, err := hkdf.Key(sha256.New, device, salt, "NRP/2 c2s", 32)
	if err != nil {
		panic(err)
	}
	s2c, err = hkdf.Key(sha256.New, device, salt, "NRP/2 s2c", 32)
	if err != nil {
		panic(err)
	}
	return
}

// Stream 每个方向使用独立实例，同方向必须串行操作。
type Stream struct {
	Key []byte
	Seq uint64
}

type Frame struct {
	Type byte
	Seq  uint64
	Body []byte
}

func (s *Stream) valid(t byte, n uint32) bool {
	if s.Seq == ^uint64(0) {
		return false
	}
	if s.Seq == 0 {
		return s.Key == nil && (t == Hello || t == Challenge) && n <= ControlMax
	}
	// 只有第二帧携带设备密钥证明。之后的帧由 TLS 记录层保证完整性。
	if s.Seq == 1 {
		return len(s.Key) == 32 && (t == Auth || t == AuthOK) && n <= ControlMax
	}
	if t == Push {
		return n <= MaxBody
	}
	if t == Ping || t == Pong || t == Sync {
		return n == 0
	}
	return t >= Ping && t <= ReceiptOK && n <= ControlMax
}

func (s *Stream) Write(w io.Writer, t byte, m proto.Message) error {
	b, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	return s.WriteBytes(w, t, b)
}

func (s *Stream) WriteBytes(w io.Writer, t byte, b []byte) error {
	if len(b) > MaxBody || !s.valid(t, uint32(len(b))) {
		return ErrFrame
	}
	capacity := HeaderSize + len(b)
	if s.Seq == 1 {
		capacity += sha256.Size
	}
	frame := make([]byte, HeaderSize, capacity)
	copy(frame, "NR\x02")
	frame[3] = t
	binary.BigEndian.PutUint32(frame[6:], uint32(len(b)))
	binary.BigEndian.PutUint64(frame[10:], s.Seq+1)
	frame = append(frame, b...)
	if s.Seq == 1 {
		mac := hmac.New(sha256.New, s.Key)
		mac.Write(frame)
		frame = mac.Sum(frame)
	}
	n, err := w.Write(frame)
	if err != nil {
		return err
	}
	if n != len(frame) {
		return io.ErrShortWrite
	}
	s.Key = nil
	s.Seq++
	return nil
}

func (s *Stream) Read(r io.Reader, maxBody uint32) (Frame, error) {
	var header [HeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return Frame{}, err
	}
	t := header[3]
	n := binary.BigEndian.Uint32(header[6:])
	seq := binary.BigEndian.Uint64(header[10:])
	if string(header[:3]) != "NR\x02" || header[4] != 0 || header[5] != 0 || n > maxBody || seq != s.Seq+1 || !s.valid(t, n) {
		return Frame{}, ErrFrame
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return Frame{}, err
	}
	if s.Seq == 1 {
		var tag [sha256.Size]byte
		if _, err := io.ReadFull(r, tag[:]); err != nil {
			return Frame{}, err
		}
		mac := hmac.New(sha256.New, s.Key)
		mac.Write(header[:])
		mac.Write(b)
		if !hmac.Equal(tag[:], mac.Sum(nil)) {
			return Frame{}, ErrFrame
		}
	}
	s.Key = nil
	s.Seq = seq
	return Frame{Type: t, Seq: seq, Body: b}, nil
}
