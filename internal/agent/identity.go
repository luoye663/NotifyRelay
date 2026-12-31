package agent

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/mldsa"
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
	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"google.golang.org/protobuf/proto"
)

var b64 = base64.RawURLEncoding.Strict()

type identity struct {
	Node, Master string
	Key          *mldsa.PrivateKey
	JoinHash     []byte
}

// 磁盘格式显式记录版本，避免把旧签名种子当作 ML-DSA 密钥。
type identityFile struct {
	Version        int
	Node, Master   string
	Seed, JoinHash []byte
}

func masterFingerprint(public []byte) string {
	sum := sha256.Sum256(public)
	return b64.EncodeToString(sum[:])
}

// 接入码使用固定长度的指纹，完整公钥在握手时经指纹核对后才可信。
func joinCode(node string, pub []byte, code string) string {
	return strings.Join([]string{"v4", node, masterFingerprint(pub), code}, ".")
}

func validFingerprint(pin string) bool {
	raw, err := b64.DecodeString(pin)
	return err == nil && len(pin) == 43 && len(raw) == sha256.Size
}

func loadIdentity(dir, code string) (identity, error) {
	path := filepath.Join(dir, "agent.identity")
	var id identity
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return id, err
	}
	if err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return id, errors.New("agent.identity must be a private regular file (0600)")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return id, err
		}
		var disk identityFile
		if json.Unmarshal(raw, &disk) != nil || len(disk.Node) != 26 || len(disk.JoinHash) != sha256.Size {
			return id, errors.New("invalid agent.identity, restore the identity or register in a new agent data directory")
		}
		switch disk.Version {
		case 0:
			if !strings.HasPrefix(code, "v4.") {
				return id, errors.New("This agent identity has expired. Issue a new code in Agents and configure a V4 AGENT_JOIN_CODE")
			}
		case 4:
			key, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), disk.Seed)
			if err != nil || !validFingerprint(disk.Master) {
				return id, errors.New("invalid Agent V4 identity")
			}
			id = identity{Node: disk.Node, Master: disk.Master, Key: key, JoinHash: disk.JoinHash}
		default:
			return id, errors.New("unsupported agent.identity version")
		}
	}
	if code == "" {
		if id.Key == nil {
			return id, errors.New("V4 registration requires a new AGENT_JOIN_CODE")
		}
		return id, nil
	}
	parts := strings.Split(code, ".")
	if len(parts) != 4 || parts[0] != "v4" || len(parts[1]) != 26 || !validFingerprint(parts[2]) || len(parts[3]) != 52 {
		return id, errors.New("invalid Agent V4 join code")
	}
	join := hash(parts[3])
	if bytes.Equal(join, id.JoinHash) && id.Node == parts[1] && id.Master == parts[2] {
		return id, nil
	}
	key, e := mldsa.GenerateKey(mldsa.MLDSA65())
	if e != nil {
		return id, e
	}
	id = identity{Node: parts[1], Master: parts[2], Key: key, JoinHash: join}
	disk := identityFile{Version: 4, Node: id.Node, Master: id.Master, Seed: key.Bytes(), JoinHash: join}
	f, e := os.CreateTemp(dir, "agent.identity-*")
	if e != nil {
		return id, e
	}
	defer os.Remove(f.Name())
	// 先保存再注册。主节点已提交但 WELCOME 丢失时，仍可用同一把私钥重试。
	if e = errors.Join(json.NewEncoder(f).Encode(disk), f.Sync(), f.Close()); e != nil {
		return id, e
	}
	return id, os.Rename(f.Name(), path)
}

// 签名密钥与数据库一起备份，TLS 证书由独立短期密钥签发，指纹随每次策略一起验证。
func (h *Hub) initIdentity(keys *secrets.Manager) error {
	ctx := context.Background()
	aad := []byte("notifyrelay:agent:signing:v4:mldsa65")
	err := storage.WithTx(ctx, h.db.Write, func(tx *sql.Tx) error {
		var sealed secrets.Ciphertext
		e := tx.QueryRow("SELECT cipher_version,nonce,ciphertext FROM agent_identity WHERE id=1").Scan(&sealed.Version, &sealed.Nonce, &sealed.Ciphertext)
		if errors.Is(e, sql.ErrNoRows) {
			h.signer, e = mldsa.GenerateKey(mldsa.MLDSA65())
			if e != nil {
				return e
			}
			sealed, e = keys.Encrypt(map[string]string{"seed": b64.EncodeToString(h.signer.Bytes())}, aad)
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
		if e != nil || len(seed) != mldsa.PrivateKeySize {
			return ErrInput
		}
		h.signer, e = mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
		return e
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
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{Subject: pkix.Name{CommonName: "NotifyRelay Agent V4"}, NotBefore: now.Add(-time.Minute * 5), NotAfter: now.Add(30 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.PublicKey(), key)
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

func (l *link) verifyPolicy(id identity, hello []byte, local bool, m *pb.Envelope) (*pb.Policy, error) {
	var p pb.Policy
	if m.Kind != pb.Envelope_POLICY || proto.Unmarshal(m.Data, &p) != nil || masterFingerprint(p.MasterKey) != id.Master {
		return nil, ErrInput
	}
	key, err := mldsa.NewPublicKey(mldsa.MLDSA65(), p.MasterKey)
	if err != nil || mldsa.Verify(key, m.Data, m.Signature, &mldsa.Options{Context: protocol + "/policy"}) != nil ||
		p.NodeId != id.Node || p.Local != local || local && p.InnerTls || !bytes.Equal(hello, p.ClientNonce) || len(p.ServerNonce) != 32 || len(p.MasterVersion) > 128 || !p.SelfUpdate {
		return nil, ErrInput
	}
	l.remoteKey, l.masterVersion = key, p.MasterVersion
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
	p, err := l.verifyPolicy(id, hello, local, m)
	if err != nil {
		return err
	}
	if p.InnerTls {
		if err = l.enableTLS(ctx, wire.PinnedTLS(p.ServerSpki), false); err != nil {
			return err
		}
	}
	auth := &pb.Envelope{Kind: pb.Envelope_AUTH, Data: id.Key.PublicKey().Bytes(), Spki: pin, Version: version}
	proof, err := l.proof(m.Data, auth)
	if err != nil {
		return err
	}
	l.challenge = proof
	auth.Signature, err = id.Key.Sign(nil, proof, &mldsa.Options{Context: protocol + "/auth"})
	if err != nil {
		return err
	}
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
	policy := &pb.Policy{NodeId: n.ID, ClientNonce: hello.Data, ServerNonce: nonce(), InnerTls: inner, Local: local, ServerSpki: wire.Fingerprint(cert.Leaf), Enroll: enroll, MasterKey: h.signer.PublicKey().Bytes(), MasterVersion: buildinfo.Version, SelfUpdate: true}
	data, err := proto.Marshal(policy)
	if err != nil {
		return nil, err
	}
	signed, err := h.signer.Sign(nil, data, &mldsa.Options{Context: protocol + "/policy"})
	if err != nil {
		return nil, err
	}
	if err = l.write(&pb.Envelope{Kind: pb.Envelope_POLICY, Data: data, Signature: signed}); err != nil {
		return nil, err
	}
	if inner {
		if err = l.enableTLS(ctx, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{*cert}}, true); err != nil {
			return nil, err
		}
	}
	m, err := l.read(ctx)
	if err != nil || m.Kind != pb.Envelope_AUTH || len(m.Data) != mldsa.MLDSA65PublicKeySize || len(m.Version) > 128 || !validFingerprint(m.Spki) {
		return nil, ErrInput
	}
	l.remoteKey, err = mldsa.NewPublicKey(mldsa.MLDSA65(), m.Data)
	if err != nil {
		return nil, ErrInput
	}
	proof, err := l.proof(data, m)
	if err != nil || mldsa.Verify(l.remoteKey, proof, m.Signature, &mldsa.Options{Context: protocol + "/auth"}) != nil {
		return nil, ErrInput
	}
	l.challenge = proof
	p := &peer{link: l, version: m.Version, local: local, inner: inner, results: make(map[string]*pendingTask), sent: make(map[string]sentConfig)}
	return p, h.activate(ctx, p, n.ID, m, proof)
}

func (h *Hub) activate(ctx context.Context, p *peer, id string, m *pb.Envelope, proof []byte) error {
	h.change.Lock()
	defer h.change.Unlock()
	var raw, spki string
	var stored, join []byte
	err := h.db.Read.QueryRowContext(ctx, `SELECT n.config,g.proxy,n.auth_public_key,coalesce(n.spki,''),n.join_hash FROM agents n JOIN agent_groups g ON g.id=n.group_id WHERE n.id=? AND (n.auth_public_key IS NOT NULL OR n.join_until>?)`, id, time.Now().UnixMilli()).Scan(&raw, &p.groupProxy, &stored, &spki, &join)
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
	h.byGroup = nil
	return nil
}
