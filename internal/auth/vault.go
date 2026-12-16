package auth

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	VaultCipherVersion      = 1
	DefaultTokenRevealTTL   = 2 * time.Minute
	MinTokenRevealTTLSecond = 30
	MaxTokenRevealTTLSecond = 900
	vaultSaltBytes          = 16
	vaultKeyBytes           = 32
)

var (
	ErrVaultLocked            = errors.New("token vault is locked or expired")
	ErrTokenSecretUnavailable = errors.New("API token secret is unavailable")
)

type TokenVault struct {
	UserID              string
	CipherVersion       int
	PublicKey           []byte
	EncryptedPrivateKey []byte
	Nonce               []byte
	KDFSalt             []byte
	KDFParams           string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type APITokenSecret struct {
	TokenID            string
	CipherVersion      int
	EphemeralPublicKey []byte
	Nonce              []byte
	Ciphertext         []byte
	UpdatedAt          time.Time
}

type VaultUnlock struct {
	GrantToken string
	ExpiresAt  time.Time
	TTLSeconds int
}

type RevealedAPIToken struct {
	ID        string
	Prefix    string
	Token     string
	ExpiresAt time.Time
}

func vaultWrapAAD(userID string) []byte {
	return []byte("notifyrelay:token-vault:privkey:v1:" + userID)
}

func tokenSecretAAD(tokenID, prefix string) []byte {
	return []byte("notifyrelay:api-token:secret:v1:" + tokenID + ":" + prefix)
}

func tokenSealInfo(tokenID string) string {
	return "notifyrelay:api-token:seal:v1:" + tokenID
}

func GenerateTokenVault(userID, password string, now time.Time) (TokenVault, error) {
	if err := ValidatePassword(password); err != nil {
		return TokenVault{}, err
	}
	privateKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return TokenVault{}, fmt.Errorf("generate vault keypair: %w", err)
	}
	privBytes := privateKey.Bytes()
	defer clear(privBytes)

	wrapped, nonce, salt, params, err := wrapVaultPrivateKey(userID, password, privBytes)
	if err != nil {
		return TokenVault{}, err
	}
	return TokenVault{
		UserID:              userID,
		CipherVersion:       VaultCipherVersion,
		PublicKey:           bytes.Clone(privateKey.PublicKey().Bytes()),
		EncryptedPrivateKey: wrapped,
		Nonce:               nonce,
		KDFSalt:             salt,
		KDFParams:           params,
		CreatedAt:           now,
		UpdatedAt:           now,
	}, nil
}

func RewrapTokenVault(vault TokenVault, oldPassword, newPassword string, now time.Time) (TokenVault, error) {
	if err := ValidatePassword(newPassword); err != nil {
		return TokenVault{}, err
	}
	_, privBytes, err := UnwrapTokenVault(vault, oldPassword)
	if err != nil {
		return TokenVault{}, err
	}
	defer clear(privBytes)

	wrapped, nonce, salt, params, err := wrapVaultPrivateKey(vault.UserID, newPassword, privBytes)
	if err != nil {
		return TokenVault{}, err
	}
	updated := vault
	updated.CipherVersion = VaultCipherVersion
	updated.EncryptedPrivateKey = wrapped
	updated.Nonce = nonce
	updated.KDFSalt = salt
	updated.KDFParams = params
	updated.UpdatedAt = now
	return updated, nil
}

func UnwrapTokenVault(vault TokenVault, password string) (*ecdh.PrivateKey, []byte, error) {
	if vault.CipherVersion != VaultCipherVersion {
		return nil, nil, errors.New("unsupported token vault cipher version")
	}
	if len(vault.KDFSalt) < 8 || len(vault.KDFSalt) > 64 {
		return nil, nil, errors.New("invalid token vault KDF salt")
	}
	memory, iterations, parallelism, err := parseVaultKDFParams(vault.KDFParams)
	if err != nil {
		return nil, nil, err
	}
	kek := argon2.IDKey([]byte(password), vault.KDFSalt, iterations, memory, parallelism, vaultKeyBytes)
	defer clear(kek)

	aead, err := newAESGCM(kek)
	if err != nil {
		return nil, nil, err
	}
	if len(vault.Nonce) != aead.NonceSize() {
		return nil, nil, errors.New("invalid token vault nonce")
	}
	privBytes, err := aead.Open(nil, vault.Nonce, vault.EncryptedPrivateKey, vaultWrapAAD(vault.UserID))
	if err != nil {
		return nil, nil, errors.New("decrypt token vault private key")
	}
	privateKey, err := ecdh.X25519().NewPrivateKey(privBytes)
	if err != nil {
		clear(privBytes)
		return nil, nil, fmt.Errorf("parse token vault private key: %w", err)
	}
	if !bytes.Equal(privateKey.PublicKey().Bytes(), vault.PublicKey) {
		clear(privBytes)
		return nil, nil, errors.New("token vault keypair mismatch")
	}
	return privateKey, privBytes, nil
}

func SealAPIToken(vaultPublicKey []byte, tokenID, prefix, plaintext string, now time.Time) (APITokenSecret, error) {
	recipient, err := ecdh.X25519().NewPublicKey(vaultPublicKey)
	if err != nil {
		return APITokenSecret{}, fmt.Errorf("parse vault public key: %w", err)
	}
	ephemeral, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return APITokenSecret{}, fmt.Errorf("generate ephemeral key: %w", err)
	}
	ephemeralPub := ephemeral.PublicKey().Bytes()

	shared, err := ephemeral.ECDH(recipient)
	if err != nil {
		return APITokenSecret{}, fmt.Errorf("derive token shared secret: %w", err)
	}
	defer clear(shared)

	aesKey, err := hkdf.Key(sha256.New, shared, ephemeralPub, tokenSealInfo(tokenID), vaultKeyBytes)
	if err != nil {
		return APITokenSecret{}, fmt.Errorf("derive token encryption key: %w", err)
	}
	defer clear(aesKey)

	aead, err := newAESGCM(aesKey)
	if err != nil {
		return APITokenSecret{}, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return APITokenSecret{}, fmt.Errorf("generate token secret nonce: %w", err)
	}
	ciphertext := aead.Seal(nil, nonce, []byte(plaintext), tokenSecretAAD(tokenID, prefix))
	return APITokenSecret{
		TokenID:            tokenID,
		CipherVersion:      VaultCipherVersion,
		EphemeralPublicKey: bytes.Clone(ephemeralPub),
		Nonce:              nonce,
		Ciphertext:         ciphertext,
		UpdatedAt:          now,
	}, nil
}

func OpenAPIToken(privateKey *ecdh.PrivateKey, secret APITokenSecret, prefix string, expectedHash []byte) (string, error) {
	if privateKey == nil {
		return "", errors.New("token vault private key is required")
	}
	if secret.CipherVersion != VaultCipherVersion {
		return "", errors.New("unsupported API token secret cipher version")
	}
	ephemeralPub, err := ecdh.X25519().NewPublicKey(secret.EphemeralPublicKey)
	if err != nil {
		return "", fmt.Errorf("parse ephemeral public key: %w", err)
	}
	shared, err := privateKey.ECDH(ephemeralPub)
	if err != nil {
		return "", fmt.Errorf("derive token shared secret: %w", err)
	}
	defer clear(shared)

	aesKey, err := hkdf.Key(sha256.New, shared, secret.EphemeralPublicKey, tokenSealInfo(secret.TokenID), vaultKeyBytes)
	if err != nil {
		return "", fmt.Errorf("derive token decryption key: %w", err)
	}
	defer clear(aesKey)

	aead, err := newAESGCM(aesKey)
	if err != nil {
		return "", err
	}
	if len(secret.Nonce) != aead.NonceSize() {
		return "", errors.New("invalid API token secret nonce")
	}
	plaintext, err := aead.Open(nil, secret.Nonce, secret.Ciphertext, tokenSecretAAD(secret.TokenID, prefix))
	if err != nil {
		return "", errors.New("decrypt API token secret")
	}
	defer clear(plaintext)

	if len(expectedHash) > 0 {
		sum := sha256.Sum256(plaintext)
		if len(expectedHash) != len(sum) || subtle.ConstantTimeCompare(sum[:], expectedHash) != 1 {
			return "", errors.New("decrypted API token hash mismatch")
		}
	}
	return string(plaintext), nil
}

func wrapVaultPrivateKey(userID, password string, privBytes []byte) (ciphertext, nonce, salt []byte, params string, err error) {
	salt = make([]byte, vaultSaltBytes)
	if _, err = io.ReadFull(rand.Reader, salt); err != nil {
		return nil, nil, nil, "", fmt.Errorf("generate vault salt: %w", err)
	}
	kek := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonParallelism, vaultKeyBytes)
	defer clear(kek)

	aead, err := newAESGCM(kek)
	if err != nil {
		return nil, nil, nil, "", err
	}
	nonce = make([]byte, aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, nil, "", fmt.Errorf("generate vault nonce: %w", err)
	}
	ciphertext = aead.Seal(nil, nonce, privBytes, vaultWrapAAD(userID))
	params = fmt.Sprintf("m=%d,t=%d,p=%d", argonMemory, argonIterations, argonParallelism)
	return ciphertext, nonce, salt, params, nil
}

func newAESGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("initialize AES: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("initialize GCM: %w", err)
	}
	return aead, nil
}

func parseVaultKDFParams(encoded string) (memory, iterations uint32, parallelism uint8, err error) {
	var m, t, p uint64
	for _, value := range strings.Split(encoded, ",") {
		pair := strings.SplitN(value, "=", 2)
		if len(pair) != 2 {
			return 0, 0, 0, errors.New("invalid token vault KDF parameters")
		}
		number, parseErr := strconv.ParseUint(pair[1], 10, 32)
		if parseErr != nil {
			return 0, 0, 0, errors.New("invalid token vault KDF parameters")
		}
		switch pair[0] {
		case "m":
			m = number
		case "t":
			t = number
		case "p":
			p = number
		default:
			return 0, 0, 0, errors.New("invalid token vault KDF parameters")
		}
	}
	if m == 0 || m > 1024*1024 || t == 0 || t > 20 || p == 0 || p > 16 {
		return 0, 0, 0, errors.New("unsafe token vault KDF parameters")
	}
	return uint32(m), uint32(t), uint8(p), nil
}
