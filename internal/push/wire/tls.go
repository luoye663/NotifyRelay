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

func clientTLS(pin string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// 本协议通过可信二维码绑定公钥，替代公共 CA 和 DNS 身份。握手完成前强制校验，
		// 包括证书有效期和自签名，未通过时禁止发送设备标识。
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
