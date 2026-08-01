// Package secrets encrypts provider credentials and manages the application master key.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	keyBytes      = 32
	keyFilename   = "master.key"
	CipherVersion = 1
)

type Ciphertext struct {
	Version    int
	Nonce      []byte
	Ciphertext []byte
}

type Manager struct {
	aead cipher.AEAD
	rand io.Reader
}

func LoadMasterKey(dataDir, encoded string) ([]byte, error) {
	if encoded != "" {
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(key) != keyBytes {
			return nil, errors.New("APP_MASTER_KEY must be Base64 encoding of exactly 32 bytes")
		}
		return key, nil
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	path := filepath.Join(dataDir, keyFilename)
	key, err := os.ReadFile(path)
	if err == nil {
		info, statErr := os.Stat(path)
		if statErr != nil {
			return nil, fmt.Errorf("inspect master key: %w", statErr)
		}
		if info.Mode().Perm() != 0o600 {
			return nil, fmt.Errorf("master key file permissions must be 0600, got %04o", info.Mode().Perm())
		}
		if len(key) != keyBytes {
			return nil, errors.New("master key file must contain exactly 32 bytes")
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read master key: %w", err)
	}
	key = make([]byte, keyBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create master key: %w", err)
	}
	if _, err := file.Write(key); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("write master key: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close master key: %w", err)
	}
	return key, nil
}

func NewManager(key []byte) (*Manager, error) {
	if len(key) != keyBytes {
		return nil, errors.New("master key must be exactly 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("initialize AES: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("initialize GCM: %w", err)
	}
	return &Manager{aead: aead, rand: rand.Reader}, nil
}

func ChannelAAD(channelID, providerType string) []byte {
	return []byte("notifyrelay:channel:" + channelID + ":provider:" + providerType)
}

func (m *Manager) Encrypt(values map[string]string, aad []byte) (Ciphertext, error) {
	plaintext, err := json.Marshal(values)
	if err != nil {
		return Ciphertext{}, errors.New("encode secret map")
	}
	nonce := make([]byte, m.aead.NonceSize())
	if _, err := io.ReadFull(m.rand, nonce); err != nil {
		return Ciphertext{}, fmt.Errorf("generate nonce: %w", err)
	}
	return Ciphertext{Version: CipherVersion, Nonce: nonce, Ciphertext: m.aead.Seal(nil, nonce, plaintext, aad)}, nil
}

func (m *Manager) Decrypt(value Ciphertext, aad []byte) (map[string]string, error) {
	if value.Version != CipherVersion || len(value.Nonce) != m.aead.NonceSize() {
		return nil, errors.New("unsupported encrypted secret")
	}
	plaintext, err := m.aead.Open(nil, value.Nonce, value.Ciphertext, aad)
	if err != nil {
		return nil, errors.New("decrypt secret")
	}
	var result map[string]string
	if err := json.Unmarshal(plaintext, &result); err != nil {
		return nil, errors.New("decode secret map")
	}
	return result, nil
}
