package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
	"google.golang.org/protobuf/proto"
)

var b64 = base64.RawURLEncoding.Strict()

type identity struct {
	Node     string
	Master   []byte
	Key      ed25519.PrivateKey
	JoinHash []byte
}

func masterFingerprint(public []byte) string {
	sum := sha256.Sum256(public)
	return b64.EncodeToString(sum[:])
}

// 接入码通过可信管理渠道传递，首次连接前就能验证策略。重新发码轮换节点身份。
func joinCode(node string, pub ed25519.PublicKey, code string) string {
	return strings.Join([]string{"v2", node, b64.EncodeToString(pub), code}, ".")
}

func loadIdentity(dir, code string) (identity, error) {
	path := filepath.Join(dir, "agent.identity")
	var id identity
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return id, err
	}
	if err == nil {
		info, statErr := os.Lstat(path)
		if statErr != nil {
			return identity{}, statErr
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return identity{}, errors.New("agent.identity must be a private regular file (0600)")
		}
		if json.Unmarshal(raw, &id) != nil || len(id.Key) != ed25519.PrivateKeySize ||
			!id.Key.Equal(ed25519.NewKeyFromSeed(id.Key.Seed())) || len(id.Master) != ed25519.PublicKeySize ||
			len(id.Node) != 26 || len(id.JoinHash) != sha256.Size {
			return identity{}, errors.New("invalid agent.identity, restore the identity or register in a new agent data directory")
		}
	}
	if code == "" {
		if err != nil {
			return id, errors.New("V2 registration requires a new AGENT_JOIN_CODE")
		}
		return id, nil
	}
	parts := strings.Split(code, ".")
	if len(parts) != 4 || parts[0] != "v2" || len(parts[1]) != 26 || len(parts[3]) != 52 {
		return id, ErrInput
	}
	pub, e := b64.DecodeString(parts[2])
	if e != nil || len(pub) != 32 {
		return id, ErrInput
	}
	join := hash(parts[3])
	if bytes.Equal(join, id.JoinHash) && id.Node == parts[1] && bytes.Equal(id.Master, pub) {
		return id, nil
	}
	_, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return id, e
	}
	id = identity{parts[1], pub, key, join}
	f, e := os.CreateTemp(dir, "agent.identity-*")
	if e != nil {
		return id, e
	}
	defer os.Remove(f.Name())
	// 先保存再注册。主节点已提交但 WELCOME 丢失时，仍可用同一把私钥重试。
	if e = errors.Join(json.NewEncoder(f).Encode(id), f.Sync(), f.Close()); e != nil {
		return id, e
	}
	return id, os.Rename(f.Name(), path)
}

// 签名密钥与数据库一起备份，TLS 证书由独立短期密钥签发，指纹随每次策略一起验证。
func (h *Hub) initIdentity(keys *secrets.Manager) error {
	ctx := context.Background()
	aad := []byte("notifyrelay:agent:signing:v2")
	err := storage.WithTx(ctx, h.db.Write, func(tx *sql.Tx) error {
		var sealed secrets.Ciphertext
		e := tx.QueryRow("SELECT cipher_version,nonce,ciphertext FROM agent_identity WHERE id=1").Scan(&sealed.Version, &sealed.Nonce, &sealed.Ciphertext)
		if errors.Is(e, sql.ErrNoRows) {
			_, h.signer, e = ed25519.GenerateKey(rand.Reader)
			if e != nil {
				return e
			}
			sealed, e = keys.Encrypt(map[string]string{"seed": b64.EncodeToString(h.signer.Seed())}, aad)
			if e != nil {
				return e
			}
			_, e = tx.Exec("INSERT INTO agent_identity VALUES(1,?,?,?)", sealed.Version, sealed.Nonce, sealed.Ciphertext)
			return e
		}
		if e != nil {
			return e
		}
		fields, e := keys.Decrypt(sealed, aad)
		if e != nil {
			return e
		}
		seed, e := b64.DecodeString(fields["seed"])
		if e != nil || len(seed) != ed25519.SeedSize {
			return ErrInput
		}
		h.signer = ed25519.NewKeyFromSeed(seed)
		return nil
	})
	if err != nil {
		return err
	}
	return h.renewTLS()
}

func (h *Hub) renewTLS() error {
	now := time.Now()
	if h.cert != nil && now.Add(24*time.Hour).Before(h.cert.Leaf.NotAfter) {
		return nil
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{Subject: pkix.Name{CommonName: "NotifyRelay Agent V3"}, NotBefore: now.Add(-time.Minute * 5), NotAfter: now.Add(30 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	h.cert = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	return nil
}

func nonce() []byte { b := make([]byte, 32); rand.Read(b); return b }

func verifyPolicy(id identity, hello []byte, local bool, m *pb.Envelope) (*pb.Policy, error) {
	var p pb.Policy
	if m.Kind != pb.Envelope_POLICY || !ed25519.Verify(id.Master, append([]byte(protocol+"/policy\x00"), m.Data...), m.Signature) ||
		proto.Unmarshal(m.Data, &p) != nil || p.NodeId != id.Node || p.Local != local || local && p.InnerTls || !bytes.Equal(hello, p.ClientNonce) || len(p.ServerNonce) != 32 {
		return nil, ErrInput
	}
	return &p, nil
}

// 身份证明绑定本次双向挑战、实际 TLS 会话、节点认证公钥和手机推送公钥，不能跨连接复用。
func (l *link) proof(raw []byte, auth *pb.Envelope) ([]byte, error) {
	sum := sha256.New()
	sum.Write([]byte(protocol + "/auth\x00"))
	sum.Write(raw)
	if l.secure != nil {
		state := l.secure.ConnectionState()
		binding, err := state.ExportKeyingMaterial(protocol, nil, 32)
		if err != nil {
			return nil, err
		}
		sum.Write(binding)
	}
	sum.Write(auth.Data)
	sum.Write([]byte(auth.Spki))
	sum.Write([]byte(auth.Version))
	return sum.Sum(nil), nil
}

func joinProof(key, proof []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(proof)
	return mac.Sum(nil)
}

func (l *link) authenticate(ctx context.Context, id identity, local bool, pin, version string) error {
	hello := nonce()
	if err := l.write(&pb.Envelope{Kind: pb.Envelope_HELLO, Id: id.Node, Data: hello}); err != nil {
		return err
	}
	m, err := l.read(ctx)
	if err != nil {
		return err
	}
	p, err := verifyPolicy(id, hello, local, m)
	if err != nil {
		return err
	}
	if p.InnerTls {
		if err = l.enableTLS(ctx, wire.PinnedTLS(p.ServerSpki), false); err != nil {
			return err
		}
	}
	auth := &pb.Envelope{Kind: pb.Envelope_AUTH, Data: id.Key.Public().(ed25519.PublicKey), Spki: pin, Version: version}
	proof, err := l.proof(m.Data, auth)
	if err != nil {
		return err
	}
	l.challenge = proof
	auth.Signature = ed25519.Sign(id.Key, proof)
	if p.Enroll {
		auth.JoinProof = joinProof(id.JoinHash, proof)
	}
	return l.write(auth)
}

func (h *Hub) accept(ctx context.Context, l *link, local bool) (*peer, error) {
	hello, err := l.read(ctx)
	if err != nil || hello.Kind != pb.Envelope_HELLO || len(hello.Id) != 26 || len(hello.Data) != 32 {
		return nil, ErrInput
	}
	var n Node
	var raw string
	var enroll bool
	err = h.db.Read.QueryRowContext(ctx, "SELECT config,auth_public_key IS NULL FROM agents WHERE id=? AND (auth_public_key IS NOT NULL OR join_until>?)", hello.Id, time.Now().UnixMilli()).Scan(&raw, &enroll)
	if err != nil || json.Unmarshal([]byte(raw), &n) != nil {
		return nil, ErrInput
	}
	h.mu.Lock()
	err = h.renewTLS()
	cert := h.cert
	inner := !local && n.agentTLS(h.agentInner)
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	policy := &pb.Policy{NodeId: n.ID, ClientNonce: hello.Data, ServerNonce: nonce(), InnerTls: inner, Local: local, ServerSpki: wire.Fingerprint(cert.Leaf), Enroll: enroll}
	data, err := proto.Marshal(policy)
	if err != nil {
		return nil, err
	}
	signed := ed25519.Sign(h.signer, append([]byte(protocol+"/policy\x00"), data...))
	if err = l.write(&pb.Envelope{Kind: pb.Envelope_POLICY, Data: data, Signature: signed}); err != nil {
		return nil, err
	}
	if inner {
		if err = l.enableTLS(ctx, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{*cert}}, true); err != nil {
			return nil, err
		}
	}
	m, err := l.read(ctx)
	if err != nil || m.Kind != pb.Envelope_AUTH || len(m.Data) != 32 || len(m.Version) > 128 {
		return nil, ErrInput
	}
	proof, err := l.proof(data, m)
	if err != nil || !ed25519.Verify(m.Data, proof, m.Signature) {
		return nil, ErrInput
	}
	l.challenge = proof
	p := &peer{link: l, updateKey: m.Data, version: m.Version, local: local, inner: inner, results: make(map[string]*pendingTask), sent: make(map[string]sentConfig)}
	return p, h.activate(ctx, p, n.ID, m, proof)
}

func (h *Hub) activate(ctx context.Context, p *peer, id string, m *pb.Envelope, proof []byte) error {
	h.change.Lock()
	defer h.change.Unlock()
	pin, err := b64.DecodeString(m.Spki)
	if err != nil || len(m.Spki) != 43 || len(pin) != 32 {
		return ErrInput
	}
	var raw, spki string
	var stored, join []byte
	err = h.db.Read.QueryRowContext(ctx, `SELECT n.config,g.proxy,n.auth_public_key,coalesce(n.spki,''),n.join_hash FROM agents n JOIN agent_groups g ON g.id=n.group_id WHERE n.id=? AND (n.auth_public_key IS NOT NULL OR n.join_until>?)`, id, time.Now().UnixMilli()).Scan(&raw, &p.groupProxy, &stored, &spki, &join)
	if err != nil || json.Unmarshal([]byte(raw), &p.node) != nil {
		return ErrInput
	}
	// 策略修改与激活串行，避免协商期间切换设置后旧连接仍可进入调度。
	if h.stopped || p.inner != (!p.local && p.node.agentTLS(h.agentInner)) {
		return ErrInput
	}
	if stored == nil {
		if len(join) != 32 || !hmac.Equal(m.JoinProof, joinProof(join, proof)) {
			return ErrInput
		}
		res, err := h.db.Write.ExecContext(ctx, `UPDATE agents SET auth_public_key=?,spki=?,join_hash=NULL,join_until=NULL WHERE id=? AND join_hash=? AND join_until>?`, m.Data, m.Spki, id, join, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrInput
		}
	} else if !bytes.Equal(m.Data, stored) || spki != m.Spki || len(m.JoinProof) != 0 {
		return ErrInput
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if old := h.peers[id]; old != nil {
		old.cancel()
	}
	h.peers[id] = p
	return nil
}
