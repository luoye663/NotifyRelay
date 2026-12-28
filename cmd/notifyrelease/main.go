// Command notifyrelease signs release manifests on the isolated release runner.
package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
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
		pub, k, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return e
		}
		f, e := os.OpenFile(os.Args[2], os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintln(f, base64.StdEncoding.EncodeToString(k.Seed()))
		if e = errors.Join(e, f.Close()); e != nil {
			return e
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return nil
	}
	if len(os.Args) != 2 {
		return errors.New("usage: notifyrelease keygen PRIVATE_FILE | notifyrelease RELEASE_DIR")
	}
	dir := os.Args[1]
	m := update.Manifest{Schema: 1, Version: os.Getenv("VERSION"), Commit: os.Getenv("COMMIT")}
	if !update.Stable(m.Version) || m.Commit == "" {
		return errors.New("missing commit or invalid version")
	}
	update.PublicKeys = os.Getenv("UPDATE_PUBLIC_KEYS")
	var keys []ed25519.PrivateKey
	for raw := range strings.SplitSeq(strings.TrimSpace(os.Getenv("UPDATE_SIGNING_PRIVATE_KEY")), ",") {
		b, e := base64.StdEncoding.DecodeString(raw)
		if e != nil || len(b) != ed25519.SeedSize {
			return errors.New("invalid signing seed")
		}
		k := ed25519.NewKeyFromSeed(b)
		pub := k.Public().(ed25519.PublicKey)
		if !strings.Contains(","+update.PublicKeys+",", ","+base64.StdEncoding.EncodeToString(pub)+",") {
			return errors.New("signing key does not match embedded key")
		}
		keys = append(keys, k)
		if m.KeyID == "" {
			m.KeyID = update.KeyID(pub)
		}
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
		sig = append(sig, base64.StdEncoding.EncodeToString(ed25519.Sign(k, body))+"\n"...)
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
