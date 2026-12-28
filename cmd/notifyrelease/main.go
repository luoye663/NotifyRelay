// Command notifyrelease signs release manifests on the isolated release runner.
package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/luoye663/NotifyRelay/internal/update"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) == 3 && os.Args[1] == "keygen" {
		k, e := mldsa.GenerateKey(mldsa.MLDSA65())
		if e != nil {
			return e
		}
		f, e := os.OpenFile(os.Args[2], os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintln(f, base64.StdEncoding.EncodeToString(k.Bytes()))
		if e = errors.Join(e, f.Close()); e != nil {
			return e
		}
		fmt.Println(base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()))
		return nil
	}
	if len(os.Args) != 2 {
		return errors.New("usage: notifyrelease keygen PRIVATE_FILE | notifyrelease RELEASE_DIR")
	}
	dir := os.Args[1]
	m := update.Manifest{Schema: update.ManifestSchema, Algorithm: update.SignatureAlgorithm, Version: os.Getenv("VERSION"), Commit: os.Getenv("COMMIT")}
	if !update.Stable(m.Version) || m.Commit == "" {
		return errors.New("missing commit or invalid version")
	}
	update.PublicKeys = os.Getenv("UPDATE_PUBLIC_KEYS")
	var keys []*mldsa.PrivateKey
	seen := make(map[string]bool)
	for raw := range strings.SplitSeq(strings.TrimSpace(os.Getenv("UPDATE_SIGNING_PRIVATE_KEY")), ",") {
		b, e := base64.StdEncoding.Strict().DecodeString(raw)
		if e != nil || len(b) != mldsa.PrivateKeySize {
			return errors.New("invalid signing seed")
		}
		k, e := mldsa.NewPrivateKey(mldsa.MLDSA65(), b)
		if e != nil {
			return errors.New("cannot load ML-DSA-65 key")
		}
		pub := k.PublicKey().Bytes()
		if !strings.Contains(","+update.PublicKeys+",", ","+base64.StdEncoding.EncodeToString(pub)+",") {
			return errors.New("signing key does not match embedded key")
		}
		id := update.KeyID(pub)
		if seen[id] || len(keys) >= update.MaxSigningKeys {
			return errors.New("duplicate or excess signing key")
		}
		seen[id] = true
		keys = append(keys, k)
		m.KeyIDs = append(m.KeyIDs, id)
	}
	var sums strings.Builder
	for _, arch := range []string{"amd64", "arm64"} {
		a, e := asset(dir, arch)
		if e != nil {
			return e
		}
		m.Assets = append(m.Assets, a)
		fmt.Fprintf(&sums, "%s  %s\n", a.SHA256, a.Filename)
	}
	body, e := json.MarshalIndent(m, "", "  ")
	if e != nil {
		return e
	}
	var sig []byte
	for _, k := range keys {
		opts := &mldsa.Options{Context: update.SignatureContext}
		raw, e := k.Sign(nil, body, opts)
		if e != nil || mldsa.Verify(k.PublicKey(), body, raw, opts) != nil {
			return errors.New("release signing failed")
		}
		sig = append(sig, base64.StdEncoding.EncodeToString(raw)+"\n"...)
	}
	if _, e = update.Verify(body, sig, m.Version); e != nil {
		return e
	}
	for name, b := range map[string][]byte{"SHA256SUMS": []byte(sums.String()), "update.json": body, "update.json.sig": sig} {
		if e = os.WriteFile(filepath.Join(dir, name), b, 0644); e != nil {
			return e
		}
	}
	return nil
}

func asset(dir, arch string) (update.Asset, error) {
	a := update.Asset{OS: "linux", Arch: arch, Filename: update.Archive(arch)}
	f, e := os.Open(filepath.Join(dir, a.Filename))
	if e != nil {
		return a, e
	}
	defer f.Close()
	h := sha256.New()
	a.Size, e = io.Copy(h, f)
	if e != nil {
		return a, e
	}
	a.SHA256 = hex.EncodeToString(h.Sum(nil))
	if _, e = f.Seek(0, 0); e != nil {
		return a, e
	}
	gz, e := gzip.NewReader(f)
	if e != nil {
		return a, e
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		entry, e := tr.Next()
		if e != nil {
			return a, e
		}
		if entry.Name == "notifyd" && entry.Typeflag == tar.TypeReg {
			h.Reset()
			if _, e = io.Copy(h, tr); e != nil {
				return a, e
			}
			a.BinarySHA256 = hex.EncodeToString(h.Sum(nil))
			return a, nil
		}
	}
}
