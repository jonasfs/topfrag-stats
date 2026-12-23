package download

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileName(t *testing.T) {
	for url, want := range map[string]string{
		"http://replay272.valve.net/730/003712345678901234567_1234567890.dem.bz2": "match730_003712345678901234567_1234567890_272.dem",
		"http://replay1.valve.net/730/003700000000000000001_0001.dem.bz2":         "match730_003700000000000000001_0001_001.dem",
		// The way CS2 names the same demo.
		"http://replay411.valve.net/730/003798765432109876543_1987654321.dem.bz2": "match730_003798765432109876543_1987654321_411.dem",
		"http://127.0.0.1:8080/730/003700000000000000001_0001.dem.bz2":            "match730_003700000000000000001_0001.dem",
	} {
		if got, err := FileName(url); err != nil || got != want {
			t.Errorf("FileName(%s) = %q, %v; want %q", url, got, err, want)
		}
	}
	for _, bad := range []string{"http://replay1.valve.net/", "http://h/a b.dem.bz2"} {
		if got, err := FileName(bad); err == nil {
			t.Errorf("FileName(%s) = %q, want an error", bad, got)
		}
	}
}

func TestSave(t *testing.T) {
	bz, err := os.ReadFile("testdata/tiny.dem.bz2")
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		switch r.URL.Path {
		case "/730/1_1.dem.bz2":
			w.Write(bz)
		case "/730/2_2.dem.bz2":
			w.Write(bz[:len(bz)/2]) // cut short
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	ctx := context.Background()

	var done, total int64
	path, err := Save(ctx, srv.Client(), srv.URL+"/730/1_1.dem.bz2", dir, []byte{0x10, 0x01}, func(d, t int64) { done, total = d, t })
	if err != nil {
		t.Fatal(err)
	}
	if done != int64(len(bz)) || total != int64(len(bz)) {
		t.Errorf("last progress = %d of %d, want %d of %d", done, total, len(bz), len(bz))
	}
	if got, _ := os.ReadFile(path); !bytes.HasPrefix(got, []byte("PBDEMS2\x00not a real demo")) {
		t.Errorf("decompressed demo = %q", got)
	}
	if got, _ := os.ReadFile(path + ".info"); !bytes.Equal(got, []byte{0x10, 0x01}) {
		t.Errorf(".info = %x", got)
	}

	// Already there (e.g. downloaded in CS2): kept, not downloaded again.
	before := requests
	if again, err := Save(ctx, srv.Client(), srv.URL+"/730/1_1.dem.bz2", dir, nil, nil); err != nil || again != path || requests != before {
		t.Errorf("second save = %s, %v after %d requests", again, err, requests-before)
	}

	if _, err := Save(ctx, srv.Client(), srv.URL+"/730/3_3.dem.bz2", dir, nil, nil); !errors.Is(err, ErrExpired) {
		t.Errorf("missing demo: %v, want ErrExpired", err)
	}
	if _, err := Save(ctx, srv.Client(), srv.URL+"/730/2_2.dem.bz2", dir, []byte{1}, nil); err == nil {
		t.Error("a truncated download was saved")
	}

	// Nothing half-written is left behind for the scanner, nor the .info of a failed download.
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := filepath.Base(path) + "," + filepath.Base(path) + ".info"; strings.Join(names, ",") != want {
		t.Errorf("folder holds %v, want %s", names, want)
	}
}
