// Package update verifies official releases and manages local version switches.
package update

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
)

// 由发布流程注入，可同时信任新旧公钥。未配置时仅提供版本检查。
var PublicKeys string

const (
	ManifestSchema     = 2
	SignatureAlgorithm = "ML-DSA-65"
	SignatureContext   = "notifyrelay/release/v2"
	MaxSigningKeys     = 8 // 轮换签名仍须放入 64 KiB 的签名文件。
	Repo               = "luoye663/NotifyRelay"
	apiURL             = "https://api.github.com/repos/" + Repo + "/releases/latest"
	maxArchive         = 128 << 20
	maxBinary          = 256 << 20
)

var stable = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func Stable(v string) bool { return len(v) <= 64 && stable.MatchString(v) }

func Newer(a, b string) bool {
	if !Stable(a) || !Stable(b) {
		return false
	}
	left, right := strings.Split(a[1:], "."), strings.Split(b[1:], ".")
	for i, x := range left {
		if len(x) != len(right[i]) {
			return len(x) > len(right[i])
		}
		if x != right[i] {
			return x > right[i]
		}
	}
	return false
}

func Archive(arch string) string { return "notifyrelay_linux_" + arch + ".tar.gz" }

type Asset struct {
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	Filename     string `json:"filename"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	BinarySHA256 string `json:"binary_sha256"`
}

type Manifest struct {
	Schema    int      `json:"schema_version"`
	Version   string   `json:"version"`
	Commit    string   `json:"commit"`
	Algorithm string   `json:"signature_algorithm"`
	KeyIDs    []string `json:"key_ids"`
	Assets    []Asset  `json:"assets"`
}

func KeyID(key []byte) string { return fmt.Sprintf("%x", sha256.Sum256(key))[:16] }

func keys() map[string]*mldsa.PublicKey {
	out := make(map[string]*mldsa.PublicKey)
	for s := range strings.SplitSeq(PublicKeys, ",") {
		b, err := base64.StdEncoding.Strict().DecodeString(s)
		if err != nil || len(out) >= MaxSigningKeys {
			return nil
		}
		k, err := mldsa.NewPublicKey(mldsa.MLDSA65(), b)
		id := KeyID(b)
		if err != nil || out[id] != nil {
			return nil
		}
		out[id] = k
	}
	return out
}

func Verify(body, sig []byte, version string) (Asset, error) {
	// 先验证原始清单。轮换期每个签名对应一个受签名保护的 key_ids 条目，
	// 旧启动器只需认识其中一把公钥。算法与用途均由本地固定。
	trusted := keys()
	signatures := strings.Fields(string(sig))
	if len(signatures) == 0 || len(signatures) > MaxSigningKeys || len(trusted) == 0 {
		return Asset{}, errors.New("Missing trusted release signature")
	}
	var m Manifest
	var signer string
	var index int
	for i, encoded := range signatures {
		b, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(b) != mldsa.MLDSA65SignatureSize {
			return Asset{}, errors.New("Invalid release signature format")
		}
		if signer == "" {
			for id, key := range trusted {
				if mldsa.Verify(key, body, b, &mldsa.Options{Context: SignatureContext}) == nil {
					signer, index = id, i
					break
				}
			}
		}
	}
	if signer == "" {
		return Asset{}, errors.New("Release signature verification failed")
	}
	if json.Unmarshal(body, &m) != nil || m.Schema != ManifestSchema || m.Algorithm != SignatureAlgorithm ||
		len(m.KeyIDs) != len(signatures) || m.KeyIDs[index] != signer || !Stable(version) || m.Version != version {
		return Asset{}, errors.New("Invalid release manifest version or signature information")
	}
	var asset Asset
	for _, a := range m.Assets {
		if a.OS != runtime.GOOS || a.Arch != runtime.GOARCH {
			continue
		}
		if asset.Size != 0 || a.Filename != Archive(runtime.GOARCH) || a.Size <= 0 || a.Size > maxArchive || len(a.SHA256) != 64 || len(a.BinarySHA256) != 64 {
			return Asset{}, errors.New("Invalid package manifest")
		}
		asset = a
	}
	if asset.Size == 0 {
		return Asset{}, errors.New("No package available for this architecture")
	}
	return asset, nil
}

func client(proxy string) (*http.Client, error) {
	p := outbound.Policy{}
	if proxy != "" {
		u, e := url.Parse(proxy)
		if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h") {
			return nil, errors.New("Invalid outbound proxy configuration")
		}
		p.ProxyURL = u
	}
	c := outbound.NewClientWithTransport(checkedTransport{p.Transport(), p}, p, true, nil, 10*time.Minute)
	redirect := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		u := req.URL
		if u.Scheme != "https" || u.Port() != "" || !(u.Host == "github.com" || u.Host == "api.github.com" || u.Host == "release-assets.githubusercontent.com" || u.Host == "objects.githubusercontent.com") {
			return outbound.ErrRedirectTarget
		}
		return redirect(req, via)
	}
	return c, nil
}

// 代理只负责拨号，所有目的地（包括初始请求）仍需在本地校验。
type checkedTransport struct {
	*http.Transport
	policy outbound.Policy
}

func (c checkedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if e := c.policy.ValidateURL(r.Context(), r.URL); e != nil {
		return nil, e
	}
	return c.Transport.RoundTrip(r)
}

func get(ctx context.Context, c *http.Client, target, etag string) (*http.Response, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "NotifyRelay-Updater")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	r, e := c.Do(req)
	if e != nil {
		return nil, errors.New("Cannot reach GitHub. Check the network and proxy")
	}
	if r.StatusCode != 200 && !(r.StatusCode == 304 && etag != "") {
		r.Body.Close()
		return nil, fmt.Errorf("GitHub returned HTTP %d", r.StatusCode)
	}
	return r, nil
}

func readSmall(r io.Reader, max int64) ([]byte, error) {
	data, e := io.ReadAll(io.LimitReader(r, max+1))
	if e != nil || int64(len(data)) > max {
		return nil, errors.New("Cannot read update file or size limit exceeded")
	}
	return data, nil
}

func fetch(ctx context.Context, c *http.Client, base, name string) ([]byte, error) {
	r, e := get(ctx, c, base+name, "")
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	return readSmall(r.Body, 64<<10)
}

func checksum(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	stat, e := f.Stat()
	if e != nil || !stat.Mode().IsRegular() || stat.Size() > maxBinary {
		return "", errors.New("Invalid executable")
	}
	h := sha256.New()
	if _, e = io.Copy(h, io.LimitReader(f, maxBinary+1)); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// 只允许发布工作流中的三个普通文件，解压目标始终使用固定名称。
func unpack(r io.Reader, dir string, a Asset) error {
	gz, e := gzip.NewReader(r)
	if e != nil {
		return e
	}
	defer gz.Close()
	tr := tar.NewReader(io.LimitReader(gz, maxBinary+(1<<20)))
	seen := map[string]bool{}
	for {
		h, e := tr.Next()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return e
		}
		if h.Typeflag != tar.TypeReg || seen[h.Name] || h.Size < 1 || h.Size > maxBinary {
			return errors.New("Invalid archive entry")
		}
		seen[h.Name] = true
		if h.Name != "notifyd" {
			if (h.Name != "notifyrelay.service" && h.Name != "notifyrelay-agent.service") || h.Size > 64<<10 {
				return errors.New("Unknown file in archive")
			}
			continue
		}
		f, e := os.OpenFile(filepath.Join(dir, "notifyd"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if e != nil {
			return e
		}
		sum := sha256.New()
		_, e = io.CopyN(io.MultiWriter(f, sum), tr, h.Size)
		if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
			return e
		}
		if hex.EncodeToString(sum.Sum(nil)) != a.BinarySHA256 {
			return errors.New("Executable SHA-256 verification failed")
		}
	}
	if !seen["notifyd"] {
		return errors.New("Archive does not contain notifyd")
	}
	return nil
}
