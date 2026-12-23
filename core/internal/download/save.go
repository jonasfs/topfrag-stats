package download

import (
	"compress/bzip2"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
)

// ErrExpired means Valve no longer has the demo (not retried).
var ErrExpired = errors.New("the demo expired")

// maxDemoSize guards the disk against a broken stream: the longest overtime matches are well under it.
const maxDemoSize = 4 << 30

// valveURL is how the Game Coordinator links demos: replay<N>.valve.net/730/<match>_<reservation>.dem.bz2.
var valveURL = regexp.MustCompile(`^replay(\d+)\.valve\.net$`)

var plainName = regexp.MustCompile(`^[0-9A-Za-z_]+$`)

// FileName is the name CS2 gives a demo it downloads from demoURL:
// match730_<match>_<reservation>_<NNN>.dem, with N from the replay server's host name, in 3 digits
// as in CS2's own (e.g. _411, _000).
func FileName(demoURL string) (string, error) {
	u, err := url.Parse(demoURL)
	if err != nil {
		return "", err
	}
	base := path.Base(u.Path)
	stem := base[:len(base)-len(path.Ext(base))] // without .bz2
	stem = stem[:len(stem)-len(path.Ext(stem))]  // without .dem
	if !plainName.MatchString(stem) {
		return "", fmt.Errorf("unexpected demo link %q", demoURL)
	}
	if m := valveURL.FindStringSubmatch(u.Hostname()); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return "", fmt.Errorf("unexpected demo link %q", demoURL)
		}
		return fmt.Sprintf("match730_%s_%03d.dem", stem, n), nil
	}
	return "match730_" + stem + ".dem", nil
}

// Save downloads the demo at demoURL into dir under CS2's file name, decompressed as CS2 does,
// with info (the match from the Game Coordinator) next to it as CS2's .dem.info file. Both are
// written to a temporary name and renamed when complete, the .info first so the scanner finds
// the demo's date, and only once the demo is complete. A demo already there (downloaded in CS2) is
// kept as is. progress, when set, gets the compressed bytes read so far and the total (-1
// when Valve doesn't say). Returns the demo's path.
func Save(ctx context.Context, client *http.Client, demoURL, dir string, info []byte, progress func(done, total int64)) (string, error) {
	name, err := FileName(demoURL)
	if err != nil {
		return "", err
	}
	dem := filepath.Join(dir, name)
	if _, err := os.Stat(dem); err == nil {
		return dem, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, demoURL, nil)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return "", ErrExpired
	case res.StatusCode != http.StatusOK:
		return "", fmt.Errorf("downloading the demo: HTTP %d", res.StatusCode)
	}
	err = writeAtomic(dem, func(w io.Writer) error {
		var body io.Reader = res.Body
		if progress != nil {
			body = &counter{r: res.Body, total: res.ContentLength, progress: progress}
		}
		n, err := io.Copy(w, io.LimitReader(bzip2.NewReader(body), maxDemoSize+1))
		if err == nil && n > maxDemoSize {
			err = errors.New("the demo is larger than any real one")
		}
		if err != nil || len(info) == 0 {
			return err
		}
		if _, err := os.Stat(dem + ".info"); !errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return writeAtomic(dem+".info", func(w io.Writer) error {
			_, err := w.Write(info)
			return err
		})
	})
	if err != nil {
		return "", err
	}
	return dem, nil
}

// writeAtomic writes a file under a temporary name the scanner ignores, then renames it.
func writeAtomic(target string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".*.part")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, target)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// counter reports the bytes read through it.
type counter struct {
	r        io.Reader
	done     int64
	total    int64
	progress func(done, total int64)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.done += int64(n)
		c.progress(c.done, c.total)
	}
	return n, err
}
