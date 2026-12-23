package game

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// resource builds a compiled resource whose DATA block holds svg after a 6-byte header, as CS2's.
func resource(svg string) []byte {
	data := append([]byte{1, 2, 3, 4, 0, 0}, svg...)
	var b bytes.Buffer
	le := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	le(uint32(0))  // file size, unused
	le(uint16(12)) // header version
	le(uint16(2))  // type version
	le(uint32(8))  // block table offset, from here (byte 8)
	le(uint32(1))  // one block
	b.WriteString("DATA")
	le(uint32(8)) // data offset, from here (byte 20) to byte 28
	le(uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

type file struct {
	ext, dir, name string
	archive        uint16
	data           []byte
}

// writeVPK writes a version 2 pak01_dir.vpk plus archive 000 holding the files.
func writeVPK(t *testing.T, dir string, files []file) {
	t.Helper()
	var tree, archive, embedded bytes.Buffer
	le := func(b *bytes.Buffer, v any) { _ = binary.Write(b, binary.LittleEndian, v) }
	cstr := func(s string) { tree.WriteString(s); tree.WriteByte(0) }
	for _, f := range files { // one extension and folder per file keeps the writer simple
		cstr(f.ext)
		cstr(f.dir)
		cstr(f.name)
		le(&tree, uint32(0))
		le(&tree, uint16(0))
		le(&tree, f.archive)
		if f.archive == archiveInDir {
			le(&tree, uint32(embedded.Len()))
			embedded.Write(f.data)
		} else {
			le(&tree, uint32(archive.Len()))
			archive.Write(f.data)
		}
		le(&tree, uint32(len(f.data)))
		le(&tree, uint16(0xffff))
		cstr("") // end of names
		cstr("") // end of folders
	}
	cstr("")
	var out bytes.Buffer
	le(&out, uint32(0x55aa1234))
	le(&out, uint32(2))
	le(&out, uint32(tree.Len()))
	out.Write(make([]byte, 16))
	out.Write(tree.Bytes())
	out.Write(embedded.Bytes())
	if err := os.WriteFile(filepath.Join(dir, "pak01_dir.vpk"), out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pak01_000.vpk"), archive.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMapIcon(t *testing.T) {
	dir := t.TempDir()
	mirage := `<svg width="32" height="32"><path d="M0 0"/></svg>`
	anubis := `<?xml version="1.0"?><svg/>`
	writeVPK(t, dir, []file{
		{"vtex_c", iconDir, "map_icon_none_png", 0, []byte("x")},
		{"vsvg_c", iconDir, "map_icon_de_mirage", 0, resource(mirage)},
		{"vsvg_c", iconDir, "map_icon_de_anubis", archiveInDir, resource(anubis)},
		{"vsvg_c", "panorama/images/other", "map_icon_de_dust2", 0, resource(mirage)},
	})
	for _, tc := range []struct{ name, want string }{
		{"de_mirage", mirage},
		{"DE_Mirage", mirage},
		{"workshop/123/de_mirage", mirage},
		{"de_anubis", anubis},
	} {
		got, err := MapIcon(dir, tc.name)
		if err != nil || string(got) != tc.want {
			t.Errorf("MapIcon(%q) = %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
	for _, name := range []string{"de_dust2", "de_cobblestone", "", "de_mirage.vsvg_c", "none_png"} {
		if _, err := MapIcon(dir, name); !errors.Is(err, ErrNoMapIcon) {
			t.Errorf("MapIcon(%q) error = %v; want ErrNoMapIcon", name, err)
		}
	}
	if _, err := MapIcon(t.TempDir(), "de_mirage"); err == nil {
		t.Error("MapIcon without a VPK succeeded")
	}
}

// TestMapIconRealInstall reads the badges of a real CS2 install when TFPARSER_TEST_CS2 names its
// game/csgo folder.
func TestMapIconRealInstall(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_CS2")
	if dir == "" {
		t.Skip("TFPARSER_TEST_CS2 not set")
	}
	for _, name := range []string{"de_mirage", "de_dust2", "de_ancient", "cs_office"} {
		svg, err := MapIcon(dir, name)
		if err != nil || !bytes.Contains(svg, []byte("<svg")) || !bytes.HasSuffix(bytes.TrimSpace(svg), []byte("</svg>")) {
			t.Errorf("MapIcon(%q): %d bytes, %v", name, len(svg), err)
		}
	}
}

// TestMapImageRealInstall reads loading screenshots from a real CS2 install (TFPARSER_TEST_CS2):
// whole PNGs, 640×360 where CS2 has that size.
func TestMapImageRealInstall(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_CS2")
	if dir == "" {
		t.Skip("TFPARSER_TEST_CS2 not set")
	}
	for _, name := range []string{"de_mirage", "de_dust2", "de_ancient", "cs_office"} {
		data, err := MapImage(dir, name)
		if err != nil {
			t.Errorf("MapImage(%q): %v", name, err)
			continue
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != 640 || cfg.Height != 360 {
			t.Errorf("MapImage(%q): %+v, %v", name, cfg, err)
		}
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			t.Errorf("MapImage(%q) decode: %v", name, err)
		}
	}
	if _, err := MapImage(dir, "de_nosuchmap"); err != ErrNoMapIcon {
		t.Errorf("unknown map: %v", err)
	}
}

func TestPNGFromTexture(t *testing.T) {
	img := append(append([]byte{}, pngSignature...), []byte("....IHDR....IEND\xae\x42\x60\x82")...)
	res := append(append([]byte("header and blocks"), img...), "trailing"...)
	got, err := pngFromTexture(res)
	if err != nil || !bytes.Equal(got, img) {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := pngFromTexture([]byte("no image")); err != ErrNoMapIcon {
		t.Errorf("no png: %v", err)
	}
}
