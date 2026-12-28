package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/luoye663/NotifyRelay/internal/buildinfo"
)

type roundTrip func(*http.Request) *http.Response

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

func TestStableAndConditionalRelease(t *testing.T) {
	for _, v := range []string{"dev", "v1.2.3-rc.1", "v1.2", "v1.02.3", "v1.0.0/../xyz", "v0.9.9"} {
		if Newer(v, "v0.9.9") {
			t.Fatal(v)
		}
	}
	if !Newer("v0.10.0", "v0.9.9") || Newer("v1.1.1", "dev") {
		t.Fatal("version ordering")
	}
	c := &http.Client{Transport: roundTrip(func(r *http.Request) *http.Response {
		if r.URL.String() != apiURL {
			t.Fatal(r.URL)
		}
		if r.Header.Get("If-None-Match") == "cached" {
			return &http.Response{StatusCode: 304, Body: http.NoBody}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"tag_name":"v2.0.0","prerelease":true}`))}
	})}
	if _, _, e := checkLatest(t.Context(), c, ""); e == nil {
		t.Fatal("accepted prerelease")
	}
	if rel, tag, e := checkLatest(t.Context(), c, "cached"); e != nil || rel != nil || tag != "cached" {
		t.Fatal(rel, tag, e)
	}
}

func signFixture(t *testing.T, version string) (map[string][]byte, Asset) {
	t.Helper()
	old := PublicKeys
	t.Cleanup(func() { PublicKeys = old })
	key, e := mldsa.GenerateKey(mldsa.MLDSA65())
	if e != nil {
		t.Fatal(e)
	}
	pub := key.PublicKey().Bytes()
	PublicKeys = base64.StdEncoding.EncodeToString(pub)
	bin := []byte("#!/bin/sh\necho 'notifyd " + version + "'\n")
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tarball := tar.NewWriter(gz)
	if e = tarball.WriteHeader(&tar.Header{Name: "notifyd", Size: int64(len(bin)), Mode: 0755}); e != nil {
		t.Fatal(e)
	}
	if _, e = tarball.Write(bin); e != nil {
		t.Fatal(e)
	}
	if e = errors.Join(tarball.Close(), gz.Close()); e != nil {
		t.Fatal(e)
	}
	a := Asset{OS: runtime.GOOS, Arch: runtime.GOARCH, Filename: Archive(runtime.GOARCH), Size: int64(b.Len()), SHA256: fmt.Sprintf("%x", sha256.Sum256(b.Bytes())), BinarySHA256: fmt.Sprintf("%x", sha256.Sum256(bin))}
	manifest, e := json.Marshal(Manifest{Schema: ManifestSchema, Algorithm: SignatureAlgorithm, Version: version, Assets: []Asset{a}, KeyIDs: []string{KeyID(pub)}})
	if e != nil {
		t.Fatal(e)
	}
	signature, e := key.Sign(nil, manifest, &mldsa.Options{Context: SignatureContext})
	if e != nil {
		t.Fatal(e)
	}
	return map[string][]byte{"update.json": manifest, "update.json.sig": []byte(base64.StdEncoding.EncodeToString(signature)), a.Filename: b.Bytes()}, a
}

func TestSignedDownloadAndSwitchRevalidation(t *testing.T) {
	const version = "v2.0.0"
	fixture, a := signFixture(t, version)
	if _, e := Verify(fixture["update.json"], fixture["update.json.sig"], "v2.0.1"); e == nil {
		t.Fatal("accepted another tag")
	}
	for _, corrupt := range []string{"update.json", "update.json.sig", a.Filename, ""} {
		t.Run("tamper_"+corrupt, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "staging")
			c := &http.Client{Transport: roundTrip(func(r *http.Request) *http.Response {
				name := filepath.Base(r.URL.Path)
				data := bytes.Clone(fixture[name])
				if name == corrupt {
					data[0] ^= 1
				}
				return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}
			})}
			m := &Manager{dir: root, restart: make(chan struct{})}
			err := m.prepareWithClient(t.Context(), dir, version, c)
			if corrupt != "" {
				if err == nil {
					t.Fatal("tampered package accepted")
				}
				if _, err = os.Stat(filepath.Join(dir, "notifyd")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("extracted before verifying")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			m.status = Status{Current: "v1.0.0", Progress: Progress{Target: version, Task: "id", Stage: "ready"}}
			if e := os.WriteFile(filepath.Join(dir, "notifyd"), []byte("changed"), 0700); e != nil {
				t.Fatal(e)
			}
			if e := m.Action("restart", version, "id", ""); e == nil {
				t.Fatal("changed binary accepted")
			}
		})
	}
}

func TestBoundedRetentionAndInterruptedTrial(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "versions")
	for i := 0; i < 12; i++ {
		if e := os.MkdirAll(filepath.Join(dir, fmt.Sprintf("v1.0.%d", i)), 0700); e != nil {
			t.Fatal(e)
		}
	}
	const current, previous = "v1.0.10", "v1.0.9"
	if e := prune(root, current, previous); e != nil {
		t.Fatal(e)
	}
	list, e := os.ReadDir(dir)
	if e != nil || len(list) != 2 || list[0].Name() != current || list[1].Name() != previous {
		t.Fatal(list, e)
	}
	l := launcher{root: root, agent: true}
	j := journal{Active: previous, Trial: current}
	if e = l.rollback(t.Context(), j); e != nil {
		t.Fatal(e)
	}
	recovered, e := load(root)
	if e != nil || recovered.Active != previous || recovered.Trial != "" || recovered.Result != "rolled_back" {
		t.Fatal(recovered, e)
	}
	list, e = os.ReadDir(dir)
	if e != nil || len(list) != 1 || list[0].Name() != previous {
		t.Fatal("removed last working version")
	}
}

func TestCommitClosesRollbackWindow(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "updates")
	if e := mkdir(root); e != nil {
		t.Fatal(e)
	}
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })
	buildinfo.Version = "v1.1.0"
	t.Setenv("NOTIFYRELAY_TRIAL", "1")
	j := journal{Active: "v1.0.0", Trial: buildinfo.Version}
	if e := save(root, "state.json", j); e != nil {
		t.Fatal(e)
	}
	if e := Commit(dir); e != nil {
		t.Fatal(e)
	}
	state, e := load(root)
	if e != nil || state.Trial != "" || state.Previous != j.Active || state.Active != j.Trial || InTrial() {
		t.Fatal(state, e)
	}
}

func TestUnsafeArchiveRejected(t *testing.T) {
	for _, h := range []*tar.Header{{Name: "../notifyd", Typeflag: tar.TypeReg, Size: 1}, {Name: "notifyd", Typeflag: tar.TypeSymlink, Linkname: "other"}} {
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		tr := tar.NewWriter(gz)
		if e := tr.WriteHeader(h); e != nil {
			t.Fatal(e)
		}
		if h.Size != 0 {
			tr.Write([]byte{'a'})
		}
		tr.Close()
		gz.Close()
		if e := unpack(&b, t.TempDir(), Asset{}); e == nil {
			t.Fatal("accepted unsafe archive")
		}
	}
}

func TestManifestRotationAndDomain(t *testing.T) {
	old := PublicKeys
	t.Cleanup(func() { PublicKeys = old })
	const version = "v2.0.1"
	fixture, asset := signFixture(t, version)
	oldKey := PublicKeys
	m := Manifest{Schema: ManifestSchema, Algorithm: SignatureAlgorithm, Version: version, Assets: []Asset{asset}}
	var signers []*mldsa.PrivateKey
	var pubs []string
	for range 2 {
		sk, e := mldsa.GenerateKey(mldsa.MLDSA65())
		if e != nil {
			t.Fatal(e)
		}
		signers = append(signers, sk)
		pubs = append(pubs, base64.StdEncoding.EncodeToString(sk.PublicKey().Bytes()))
		m.KeyIDs = append(m.KeyIDs, KeyID(sk.PublicKey().Bytes()))
	}
	signed := func(m Manifest, domain string) ([]byte, []byte) {
		body, e := json.Marshal(m)
		if e != nil {
			t.Fatal(e)
		}
		var signatures []string
		for _, sk := range signers {
			raw, e := sk.Sign(nil, body, &mldsa.Options{Context: domain})
			if e != nil {
				t.Fatal(e)
			}
			signatures = append(signatures, base64.StdEncoding.EncodeToString(raw))
		}
		return body, []byte(strings.Join(signatures, "\n"))
	}
	body, sig := signed(m, SignatureContext)
	for _, trusted := range []string{pubs[0], pubs[1], strings.Join(pubs, ",")} {
		PublicKeys = trusted
		if _, e := Verify(body, sig, version); e != nil {
			t.Fatal(e)
		}
	}
	reject := func(data, signature []byte) {
		t.Helper()
		if _, e := Verify(data, signature, version); e == nil {
			t.Fatal("unexpectedly accepted release")
		}
	}
	reject(fixture["update.json"], fixture["update.json.sig"])
	reject(body, sig[:len(sig)-1])
	reject(signed(m, "notifyrelay.agent.v4/policy"))
	m.Schema = 1
	reject(signed(m, SignatureContext))
	m.Schema = ManifestSchema
	m.Algorithm = "Ed25519"
	reject(signed(m, SignatureContext))
	PublicKeys = oldKey
	reject(body, sig)
}

func TestUntrustedStagingRequiresNewDownload(t *testing.T) {
	const target = "v2.1.0"
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })
	buildinfo.Version = "v2.0.0"
	t.Setenv(baseEnv, buildinfo.Version)
	_, _ = signFixture(t, target)
	dir := t.TempDir()
	stage := filepath.Join(dir, "updates", "staging")
	if err := mkdir(stage); err != nil {
		t.Fatal(err)
	}
	if err := save(stage, "ready.json", Progress{Stage: "ready", Target: target, Task: "old"}); err != nil {
		t.Fatal(err)
	}
	s := New(dir).Status()
	if s.Stage != "failed" || s.Error == "" {
		t.Fatalf("untrusted staged program reported as ready: %+v", s)
	}
}
