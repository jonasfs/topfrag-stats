package importer

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/zeebo/blake3"

	"topfrag.org/tfparser/core/internal/store"
)

// compressed are the suffixes of compressed demos the parser reads.
var compressed = []string{".dem.zst", ".dem.bz2", ".dem.gz"}

// isDemo reports whether a file name looks like a demo. The parser checks the content anyway.
func isDemo(name string) bool {
	name = strings.ToLower(name)
	if strings.HasSuffix(name, ".dem") {
		return true
	}
	for _, ext := range compressed {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

// settle is how long a file must stay unmodified before it's read: it may still be being written,
// by the game or a download.
const settle = 5 * time.Second

// ScanResult is what a folder scan found.
type ScanResult struct {
	Seen, Hashed, Missing int
	// Files skipped because they changed in the last few seconds: scan again soon.
	Unsettled int
	// Demos whose content wasn't known before this scan.
	NewDemos []int64
}

// Scan walks a folder and records its demo files. Files whose size and modification time
// are unchanged since the last scan aren't read again; new and changed ones are hashed. Known
// files no longer found are marked missing. Unreadable subfolders are skipped.
func Scan(ctx context.Context, st *store.Store, folder string) (ScanResult, error) {
	return ScanWith(ctx, st, folder, nil)
}

// ScanWith is Scan, calling onNew with each demo not known before as soon as it's recorded. Files
// are listed first and hashed newest first, so the latest matches can be read while the
// rest of a large folder is still being hashed.
func ScanWith(ctx context.Context, st *store.Store, folder string, onNew func(demoID int64)) (ScanResult, error) {
	var res ScanResult
	known, err := st.FilesIn(ctx, folder)
	if err != nil {
		return res, err
	}
	if _, err := os.Stat(folder); err != nil {
		return res, err // a missing or disconnected folder: don't mark everything missing
	}
	type candidate struct {
		path string
		info fs.FileInfo
	}
	var toHash []candidate
	seen := map[string]bool{}
	now := time.Now()
	err = filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			if d != nil && d.IsDir() && path != folder {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !isDemo(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err == nil && d.Type()&fs.ModeSymlink != 0 {
			info, err = os.Stat(path) // the demo it points to, not the link
		}
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		seen[path] = true
		res.Seen++
		k, ok := known[path]
		if ok && k.Size == info.Size() && k.ModifiedAt.Equal(info.ModTime().Truncate(time.Millisecond)) {
			if !k.Present {
				return st.SetFilePresent(ctx, path, true)
			}
			return nil
		}
		if now.Sub(info.ModTime()) < settle {
			res.Unsettled++
			delete(seen, path) // not decided yet: neither known nor missing
			return nil
		}
		toHash = append(toHash, candidate{path, info})
		return nil
	})
	if err != nil {
		return res, err
	}
	sort.SliceStable(toHash, func(i, j int) bool { return toHash[i].info.ModTime().After(toHash[j].info.ModTime()) })
	for _, c := range toHash {
		isNew, err := addFile(ctx, st, c.path, c.info)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return res, err
			}
			continue // unreadable now: the next scan tries again
		}
		res.Hashed++
		if isNew >= 0 {
			res.NewDemos = append(res.NewDemos, isNew)
			if onNew != nil {
				onNew(isNew)
			}
		}
	}
	for path, k := range known {
		if !seen[path] && k.Present {
			if err := st.SetFilePresent(ctx, path, false); err != nil {
				return res, err
			}
			res.Missing++
		}
	}
	return res, nil
}

// addFile hashes a new or changed file and records it. It returns the demo's ID if no file had
// this content before, -1 otherwise.
func addFile(ctx context.Context, st *store.Store, path string, info fs.FileInfo) (int64, error) {
	hash, err := hashFile(ctx, path)
	if err != nil {
		return -1, err
	}
	id, created, err := st.AddDemo(ctx, hash)
	if err != nil {
		return -1, err
	}
	mod := info.ModTime().Truncate(time.Millisecond)
	if err := st.SaveFile(ctx, store.File{Path: path, Size: info.Size(), ModifiedAt: mod, DemoID: id}); err != nil {
		return -1, err
	}
	at, source := matchDate(path, mod)
	if err := st.SetDemoDate(ctx, id, at, source); err != nil {
		return -1, err
	}
	if !created {
		return -1, nil
	}
	return id, nil
}

// hashFile is the file's BLAKE3 hash.
func hashFile(ctx context.Context, path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := blake3.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			return h.Sum(nil), nil
		} else if err != nil {
			return nil, err
		}
	}
}

// CountDemos counts the demos in a folder and its subfolders and their size, for folder
// suggestions; unreadable parts are skipped.
func CountDemos(ctx context.Context, folder string) (n int, size int64) {
	filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if d != nil && d.IsDir() && path != folder {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !isDemo(d.Name()) {
			return nil
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			n++
			size += info.Size()
		}
		return nil
	})
	return n, size
}
