package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"errors"
	"time"

	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

const renewBefore = 30 * 24 * time.Hour
const identityAAD = "notifyrelay:push:tls:identity:v1"

var ErrIdentity = errors.New("invalid push TLS identity")

// 身份在 SQLite 事务中首次创建或续签。只有完整提交的证书才对新握手可见。
// 续签固定原密钥，客户端保存的 SPKI 指纹不随证书有效期或连接地址变化。
func (s *Service) loadIdentity(ctx context.Context, now time.Time) error {
	var cert *tls.Certificate
	event := ""
	err := storage.WithTx(ctx, s.db.Write, func(tx *sql.Tx) error {
		var version sql.NullInt64
		var sealed secrets.Ciphertext
		err := tx.QueryRowContext(ctx, "SELECT cipher_version,nonce,ciphertext FROM push_tls_identity WHERE id=1").Scan(&version, &sealed.Nonce, &sealed.Ciphertext)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrIdentity
		}
		if err != nil {
			return err
		}
		var key *ecdsa.PrivateKey
		if version.Valid {
			sealed.Version = int(version.Int64)
			values, err := s.secrets.Decrypt(sealed, []byte(identityAAD))
			if err != nil {
				return errors.Join(ErrIdentity, err)
			}
			der, err := encoding.DecodeString(values["private_key"])
			if err != nil {
				return ErrIdentity
			}
			key, err = x509.ParseECPrivateKey(der)
			if err != nil || key.Curve != elliptic.P256() {
				return ErrIdentity
			}
			raw, err := encoding.DecodeString(values["certificate"])
			if err != nil {
				return ErrIdentity
			}
			leaf, err := x509.ParseCertificate(raw)
			if err != nil || !key.PublicKey.Equal(leaf.PublicKey) || leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
				return ErrIdentity
			}
			if prev := s.certificate.Load(); prev != nil && !key.PublicKey.Equal(prev.Leaf.PublicKey) {
				return ErrIdentity
			}
			if now.Before(leaf.NotBefore) {
				return errors.Join(ErrIdentity, errors.New("certificate not yet valid, check system time"))
			}
			if now.Add(renewBefore).Before(leaf.NotAfter) {
				cert = &tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key, Leaf: leaf}
				return nil
			}
			event = "tls_renewed"
		} else {
			if s.certificate.Load() != nil {
				return ErrIdentity
			}
			var err error
			key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				return err
			}
			event = "tls_created"
		}
		cert, err = issueCertificate(key, now)
		if err != nil {
			return err
		}
		raw := cert.Certificate[0]
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return err
		}
		sealed, err = s.secrets.Encrypt(map[string]string{"private_key": encoding.EncodeToString(der), "certificate": encoding.EncodeToString(raw)}, []byte(identityAAD))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE push_tls_identity SET cipher_version=?,nonce=?,ciphertext=? WHERE id=1", sealed.Version, sealed.Nonce, sealed.Ciphertext)
		return err
	})
	if err != nil {
		return err
	}
	s.certificate.Store(cert)
	if event != "" {
		s.counts.WithLabelValues(event).Inc()
	}
	return nil
}

// 各种部署方式共用同一证书模板。自签证书的 Subject 同时是 Issuer，JVM 会拒绝空的签发者名称。
func issueCertificate(key *ecdsa.PrivateKey, now time.Time) (*tls.Certificate, error) {
	// 允许少量时钟误差。服务身份由带外指纹标识，与 DNS 和 IP 地址无关。
	tmpl := &x509.Certificate{
		Subject:   pkix.Name{CommonName: "NotifyRelay Push"},
		NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	raw, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(raw)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key, Leaf: leaf}, nil
}

// 整个监听器共用一份不可变 TLS 配置，握手快路径只读原子指针。
func (s *Service) serverTLS() *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			cert := s.certificate.Load()
			now := time.Now()
			if cert == nil || now.Before(cert.Leaf.NotBefore) || !now.Before(cert.Leaf.NotAfter) {
				return nil, ErrIdentity
			}
			return cert, nil
		},
	}
}

func (s *Service) maintainCertificate(ctx context.Context, lnClose func() error) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			cert := s.certificate.Load()
			// 每小时核对一次持久化身份，检测密文损坏或绑定的公钥发生变化。
			if err := s.loadIdentity(ctx, now); err != nil && ctx.Err() == nil {
				s.counts.WithLabelValues("tls_identity_failed").Inc()
				s.log.Error("cannot refresh push TLS identity", "error", err)
				// 临时写入失败仍可使用尚未过期的证书。过期后停止监听并保留管理端。
				if !now.Before(cert.Leaf.NotAfter) || errors.Is(err, ErrIdentity) {
					lnClose()
					return
				}
			}
		}
	}
}

func (s *Service) TLSIdentity() (string, int64) {
	cert := s.certificate.Load()
	if cert == nil {
		return "", 0
	}
	return wire.Fingerprint(cert.Leaf), cert.Leaf.NotAfter.UnixMilli()
}
