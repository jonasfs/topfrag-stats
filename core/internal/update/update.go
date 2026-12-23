// Package update finds, checks and runs new versions of TopFrag Stats. A small file beside the
// installer says which version is the latest; it's signed with a key only the developer has, and
// carries the installer's hash, so neither can be swapped by whoever serves them.
package update

import (
	"context"
	"crypto/ed25519"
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
	"strconv"
	"strings"
	"time"
)

// URL is where latest.json, latest.json.sig and the installer are, e.g.
// "https://github.com/<owner>/<repository>/releases/latest/download/". Empty: no update checks.
var URL = ""

// Page is where people download TopFrag Stats by hand, for copies that can't update themselves.
var Page = ""

// Key is the public half of the signing key (cmd/signupdate); updates signed with another are refused.
var Key = "aX0nasYD7dcWRSITgDAL1xxLgmVnSDiC0OGsvDCZIh4="

const (
	// ManifestName and SignatureName are the files beside the installer.
	ManifestName  = "latest.json"
	SignatureName = "latest.json.sig"

	maxManifest = 64 << 10
	maxSetup    = 500 << 20
)

// AppID names this app in the manifest. It's the app's name up to 0.9.1, whose copies accept no other:
// it can't change.
const AppID = "TFParser"

// Manifest is latest.json.
type Manifest struct {
	App     string `json:"app"` // always AppID: the signature is only good for this
	Version string `json:"version"`
	File    string `json:"file"` // the installer's name, beside this file
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	// The latest versions of CHANGELOG.md, so someone who skipped a few sees them all.
	Changes []Change `json:"changes,omitempty"`
}

// Source is where updates come from.
type Source struct {
	URL, Page, Key string
	HTTP           *http.Client
}

// Default is the app's own source; nil when none is set.
func Default() *Source {
	if URL == "" {
		return nil
	}
	return &Source{URL: URL, Page: Page, Key: Key, HTTP: &http.Client{Timeout: 30 * time.Minute}}
}

// ErrUnreachable is any problem getting a file, as opposed to one with what was in it.
var ErrUnreachable = errors.New("the update server can't be reached")

// Latest is the newest version published, with its signature checked.
func (s *Source) Latest(ctx context.Context) (*Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	data, err := s.get(ctx, ManifestName)
	if err != nil {
		return nil, err
	}
	sig, err := s.get(ctx, SignatureName)
	if err != nil {
		return nil, err
	}
	return Verify(data, string(sig), s.Key)
}

// Verify reads a manifest signed with the key.
func Verify(data []byte, signature, key string) (*Manifest, error) {
	pub, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("this build has no key to check updates with")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signature))
	if err != nil || !ed25519.Verify(pub, data, sig) {
		return nil, errors.New("the update isn't signed by TopFrag Stats' developer")
	}
	m := &Manifest{}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("the update file can't be read: %w", err)
	}
	if _, ok := parse(m.Version); !ok || m.App != AppID || m.File == "" || m.File != filepath.Base(m.File) || strings.ContainsAny(m.File, `\/:?#`) ||
		m.Size <= 0 || m.Size > maxSetup || len(m.SHA256) != 2*sha256.Size {
		return nil, errors.New("the update file isn't valid")
	}
	return m, nil
}

func (s *Source) open(ctx context.Context, name string) (*http.Response, error) {
	u, err := url.JoinPath(s.URL, name)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "TopFragStats")
	res, err := s.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("%w: %s for %s", ErrUnreachable, res.Status, name)
	}
	return res, nil
}

func (s *Source) get(ctx context.Context, name string) ([]byte, error) {
	res, err := s.open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxManifest+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if len(data) > maxManifest {
		return nil, fmt.Errorf("%s is too large", name)
	}
	return data, nil
}

// Download saves the manifest's installer in folder and returns its path. Only a file with exactly
// the signed size and hash is kept.
func (s *Source) Download(ctx context.Context, m *Manifest, folder string, progress func(percent int)) (path string, err error) {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	res, err := s.open(ctx, m.File)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	path = filepath.Join(folder, "TopFragStats-setup.exe")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return "", err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path)
			path = ""
		}
	}()
	h := sha256.New()
	buf := make([]byte, 256<<10)
	var n int64
	last := -1
	for {
		k, rerr := res.Body.Read(buf)
		if n += int64(k); n > m.Size {
			return path, errors.New("the download isn't the file that was signed")
		}
		h.Write(buf[:k])
		if _, err := f.Write(buf[:k]); err != nil {
			return path, err
		}
		if p := int(100 * n / m.Size); p != last {
			last = p
			progress(p)
		}
		if rerr == io.EOF {
			break
		} else if rerr != nil {
			return path, fmt.Errorf("%w: %v", ErrUnreachable, rerr)
		}
	}
	if n != m.Size || hex.EncodeToString(h.Sum(nil)) != strings.ToLower(m.SHA256) {
		return path, errors.New("the download isn't the file that was signed")
	}
	return path, nil
}

// Newer is whether version a is newer than b. Development builds ("dev") are never out of date.
func Newer(a, b string) bool {
	x, ok := parse(a)
	y, ok2 := parse(b)
	if !ok || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func parse(v string) (out [3]int, ok bool) {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p != strconv.Itoa(n) {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
