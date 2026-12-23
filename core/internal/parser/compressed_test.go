package parser

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

// TestCompressedDemos compresses the smallest demo under $TFPARSER_TEST_DEMOS with zstd, bzip2 and
// gzip, and checks each parses exactly like the original.
func TestCompressedDemos(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_DEMOS")
	if dir == "" {
		t.Skip("set TFPARSER_TEST_DEMOS to a folder of demos to run this test")
	}
	var smallest string
	var size int64
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".dem") {
			return nil
		}
		if info, err := os.Stat(path); err == nil && (smallest == "" || info.Size() < size) {
			smallest, size = path, info.Size()
		}
		return nil
	})
	if smallest == "" {
		t.Fatalf("no .dem files under %s", dir)
	}
	want, err := Parse(smallest)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"zstd", "bzip2", "gzip"} {
		t.Run(tool, func(t *testing.T) {
			if _, err := exec.LookPath(tool); err != nil {
				t.Skipf("%s not installed", tool)
			}
			// No telling extension: formats are recognized by their content.
			out := filepath.Join(t.TempDir(), "demo")
			f, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(tool, "-c", "-f", smallest)
			cmd.Stdout = f
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			f.Close()
			got, err := Parse(out)
			if err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(got, want) {
				t.Error("result differs from the uncompressed demo")
			}
		})
	}
}

// TestDeterministic parses the same demo twice: results must be identical, so that reparsing an
// unchanged demo with the same parser changes nothing.
func TestDeterministic(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_DEMOS")
	if dir == "" {
		t.Skip("set TFPARSER_TEST_DEMOS to a folder of demos to run this test")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.dem"))
	if len(files) == 0 {
		t.Fatalf("no .dem files in %s", dir)
	}
	a, err := Parse(files[0])
	if err != nil {
		t.Fatal(err)
	}
	b, err := Parse(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(a, b) {
		t.Error("two parses of the same demo differ")
	}
}
