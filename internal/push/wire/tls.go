package wire

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"time"
)

func Fingerprint(leaf *x509.Certificate) string {
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

var ErrIdentity = errors.New("push server certificate or public key mismatch")

// PinnedTLS 根据可信配置中的公钥指纹验证隧道内的自签证书。
func PinnedTLS(pin string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// 通过签名策略或已认证的节点目录绑定公钥。握手完成前校验
		// 公钥指纹、证书有效期和自签名，失败时禁止发送认证信息。
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) != 1 {
				return ErrIdentity
			}
			leaf := state.PeerCertificates[0]
			now := time.Now()
			if Fingerprint(leaf) != pin || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) ||
				leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
				return ErrIdentity
			}
			return nil
		},
	}
}
