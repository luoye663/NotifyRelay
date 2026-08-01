package secrets

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMasterKeyLoadGenerateAndPermissions(t *testing.T) {
	directory := t.TempDir()
	key, err := LoadMasterKey(directory, "")
	if err != nil || len(key) != 32 {
		t.Fatalf("LoadMasterKey() = %d bytes, %v", len(key), err)
	}
	info, err := os.Stat(filepath.Join(directory, keyFilename))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("master key mode = %v, %v", info.Mode().Perm(), err)
	}
	loaded, err := LoadMasterKey(directory, "")
	if err != nil || !bytes.Equal(key, loaded) {
		t.Fatalf("reloaded key mismatch: %v", err)
	}
	if err := os.Chmod(filepath.Join(directory, keyFilename), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMasterKey(directory, ""); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("insecure permissions error = %v", err)
	}
}

func TestEnvironmentMasterKey(t *testing.T) {
	want := bytes.Repeat([]byte{7}, 32)
	got, err := LoadMasterKey(t.TempDir(), base64.StdEncoding.EncodeToString(want))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("LoadMasterKey() mismatch: %v", err)
	}
	if _, err := LoadMasterKey(t.TempDir(), "not-a-key"); err == nil {
		t.Fatal("invalid environment key accepted")
	}
}

func TestAESGCMRoundTripAndAuthentication(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 32)
	manager, _ := NewManager(key)
	aad := ChannelAAD("channel-1", "smtp")
	want := map[string]string{"password": "private", "username": "relay"}
	first, err := manager.Encrypt(want, aad)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := manager.Encrypt(want, aad)
	if bytes.Equal(first.Nonce, second.Nonce) || bytes.Equal(first.Ciphertext, second.Ciphertext) {
		t.Fatal("repeated encryption produced identical output")
	}
	got, err := manager.Decrypt(first, aad)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Decrypt() = %v, %v", got, err)
	}
	if _, err := manager.Decrypt(first, ChannelAAD("other", "smtp")); err == nil {
		t.Fatal("wrong AAD accepted")
	}
	other, _ := NewManager(bytes.Repeat([]byte{2}, 32))
	if _, err := other.Decrypt(first, aad); err == nil {
		t.Fatal("wrong key accepted")
	}
}
