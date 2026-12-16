package auth

import (
	"bytes"
	"crypto/sha256"
	"testing"
	"time"
)

func TestTokenVaultSealOpenAndRewrapAcrossPasswordChange(t *testing.T) {
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	oldPassword := "correct horse battery"
	newPassword := "another strong passphrase!"

	vault, err := GenerateTokenVault("user-1", oldPassword, now)
	if err != nil {
		t.Fatalf("GenerateTokenVault() error = %v", err)
	}

	plaintext := "nr_live_example_secret_token_value_123456"
	hash := sha256.Sum256([]byte(plaintext))
	secret, err := SealAPIToken(vault.PublicKey, "tok-1", plaintext[:20], plaintext, now)
	if err != nil {
		t.Fatalf("SealAPIToken() error = %v", err)
	}
	if bytes.Contains(secret.Ciphertext, []byte(plaintext)) {
		t.Fatal("ciphertext contains plaintext token")
	}

	// Wrong password fails to unwrap.
	if _, _, err := UnwrapTokenVault(vault, "wrong password value"); err == nil {
		t.Fatal("UnwrapTokenVault() succeeded with wrong password")
	}

	// Original password unwraps and opens token.
	priv, rawPriv, err := UnwrapTokenVault(vault, oldPassword)
	if err != nil {
		t.Fatalf("UnwrapTokenVault() error = %v", err)
	}
	defer clear(rawPriv)

	got, err := OpenAPIToken(priv, secret, plaintext[:20], hash[:])
	if err != nil || got != plaintext {
		t.Fatalf("OpenAPIToken() = %q, %v; want %q", got, err, plaintext)
	}

	// Tampered AAD (prefix or token ID) fails.
	if _, err := OpenAPIToken(priv, secret, "nr_live_other_prefix", hash[:]); err == nil {
		t.Fatal("OpenAPIToken() succeeded with mismatched prefix AAD")
	}
	tampered := secret
	tampered.TokenID = "tok-2"
	if _, err := OpenAPIToken(priv, tampered, plaintext[:20], hash[:]); err == nil {
		t.Fatal("OpenAPIToken() succeeded with mismatched token ID")
	}

	// Rewrap with new password keeps public key identical and decrypts previously sealed tokens.
	rewrapped, err := RewrapTokenVault(vault, oldPassword, newPassword, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("RewrapTokenVault() error = %v", err)
	}
	if !bytes.Equal(rewrapped.PublicKey, vault.PublicKey) {
		t.Fatal("rewrapped vault changed public key")
	}
	if bytes.Equal(rewrapped.KDFSalt, vault.KDFSalt) || bytes.Equal(rewrapped.Nonce, vault.Nonce) {
		t.Fatal("rewrapped vault reused salt or nonce")
	}
	if _, _, err := UnwrapTokenVault(rewrapped, oldPassword); err == nil {
		t.Fatal("rewrapped vault still unwrapped with old password")
	}

	newPriv, newRawPriv, err := UnwrapTokenVault(rewrapped, newPassword)
	if err != nil {
		t.Fatalf("UnwrapTokenVault(newPassword) error = %v", err)
	}
	defer clear(newRawPriv)

	gotAfterChange, err := OpenAPIToken(newPriv, secret, plaintext[:20], hash[:])
	if err != nil || gotAfterChange != plaintext {
		t.Fatalf("OpenAPIToken() after password change = %q, %v; want %q", gotAfterChange, err, plaintext)
	}
}
