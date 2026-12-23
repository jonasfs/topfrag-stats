package game

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Map badges come from the user's CS2 install, not from TopFrag Stats: CS2 keeps them as SVGs in its
// game files (pak01_dir.vpk, panorama/images/map_icons/map_icon_<map>.vsvg_c). Valve's art isn't
// shipped with the app.

// ErrNoMapIcon means CS2 has no badge for the map (old CSGO maps, workshop maps).
var ErrNoMapIcon = errors.New("no badge for this map")

const iconDir = "panorama/images/map_icons"

// Maps' loading screenshots, as compiled textures holding a PNG: <shotDir>/360p/de_mirage_png.vtex_c
// (640×360; newer maps only in 720p and 1080p).
const shotDir = iconDir + "/screenshots"

// vpkEntry is where a file is kept: archive pak01_NNN.vpk (or the directory file itself), at
// offset, length bytes, after preload bytes kept in the directory.
type vpkEntry struct {
	archive uint16
	offset  uint32
	length  uint32
	preload []byte
}

// iconIndex is the icon part of a VPK directory, read once per install and re-read when the game
// updates.
type iconIndex struct {
	dir     string
	modTime time.Time
	iconSets
}

// iconSets are the icons a VPK directory holds, by name.
type iconSets struct {
	entries map[string]vpkEntry // map name ("de_mirage") → entry
	ranks   map[string]vpkEntry // rank icon or Premier background name ("skillgroup13") → entry
	shots   map[string]vpkEntry // map name → its loading screenshot, 360p or else 720p
	weapons map[string]vpkEntry // equipment icon name ("ak47") → entry
}

var (
	iconMu    sync.Mutex
	iconCache *iconIndex
)

// MapIcon returns the SVG badge of a map ("de_mirage", "workshop/123/de_x") from CS2's game/csgo
// folder.
func MapIcon(csgo, mapName string) ([]byte, error) {
	name := strings.ToLower(mapName[strings.LastIndexAny(mapName, `/\`)+1:])
	if name == "" || strings.Contains(name, ".") {
		return nil, ErrNoMapIcon
	}
	dirFile := filepath.Join(csgo, "pak01_dir.vpk")
	idx, err := loadIconIndex(dirFile)
	if err != nil {
		return nil, err
	}
	e, ok := idx.entries[name]
	if !ok {
		return nil, ErrNoMapIcon
	}
	return readSVG(csgo, dirFile, e)
}

// MapImage returns a map's loading screenshot from CS2's game/csgo folder: a PNG, 640×360 (or
// 1280×720 for maps CS2 has no smaller one for). ErrNoMapIcon when CS2 has none.
func MapImage(csgo, mapName string) ([]byte, error) {
	name := strings.ToLower(mapName[strings.LastIndexAny(mapName, `/\`)+1:])
	if name == "" || strings.Contains(name, ".") {
		return nil, ErrNoMapIcon
	}
	dirFile := filepath.Join(csgo, "pak01_dir.vpk")
	idx, err := loadIconIndex(dirFile)
	if err != nil {
		return nil, err
	}
	e, ok := idx.shots[name]
	if !ok {
		return nil, ErrNoMapIcon
	}
	data, err := readEntry(csgo, dirFile, e)
	if err != nil {
		return nil, err
	}
	return pngFromTexture(data)
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// pngFromTexture takes the PNG out of a compiled Source 2 texture whose image format is PNG
// (Panorama's images): the file is kept whole after the resource's blocks.
func pngFromTexture(res []byte) ([]byte, error) {
	at := bytes.Index(res, pngSignature)
	if at < 0 {
		return nil, ErrNoMapIcon
	}
	img := res[at:]
	end := bytes.Index(img, []byte("IEND"))
	if end < 0 || end+8 > len(img) {
		return nil, ErrNoMapIcon
	}
	return img[:end+8], nil // the IEND chunk's type and CRC
}

func readSVG(csgo, dirFile string, e vpkEntry) ([]byte, error) {
	data, err := readEntry(csgo, dirFile, e)
	if err != nil {
		return nil, err
	}
	return svgFromResource(data)
}

func loadIconIndex(dirFile string) (*iconIndex, error) {
	info, err := os.Stat(dirFile)
	if err != nil {
		return nil, err
	}
	iconMu.Lock()
	defer iconMu.Unlock()
	if c := iconCache; c != nil && c.dir == dirFile && c.modTime.Equal(info.ModTime()) {
		return c, nil
	}
	f, err := os.Open(dirFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sets, err := readIconEntries(f)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", dirFile, err)
	}
	iconCache = &iconIndex{dir: dirFile, modTime: info.ModTime(), iconSets: sets}
	logRankIcons(sets.ranks)
	return iconCache, nil
}

// archiveInDir marks a file kept in the directory file, after its tree.
const archiveInDir = 0x7fff

// readIconEntries reads a VPK (version 1 or 2) directory tree and keeps the map badges, the rank
// icons, the Premier rating backgrounds, the maps' loading screenshots and the weapon icons.
func readIconEntries(r io.Reader) (sets iconSets, err error) {
	var head struct{ Signature, Version, TreeSize uint32 }
	if err := binary.Read(r, binary.LittleEndian, &head); err != nil {
		return iconSets{}, err
	}
	if head.Signature != 0x55aa1234 {
		return iconSets{}, errors.New("not a VPK file")
	}
	headerSize := uint32(12)
	switch head.Version {
	case 1:
	case 2:
		if _, err := io.CopyN(io.Discard, r, 16); err != nil {
			return iconSets{}, err
		}
		headerSize = 28
	default:
		return iconSets{}, fmt.Errorf("VPK version %d", head.Version)
	}
	tree := make([]byte, head.TreeSize)
	if _, err := io.ReadFull(r, tree); err != nil {
		return iconSets{}, err
	}
	p := 0
	str := func() (string, error) {
		end := bytes.IndexByte(tree[p:], 0)
		if end < 0 {
			return "", io.ErrUnexpectedEOF
		}
		s := string(tree[p : p+end])
		p += end + 1
		return s, nil
	}
	sets = iconSets{entries: map[string]vpkEntry{}, ranks: map[string]vpkEntry{}, shots: map[string]vpkEntry{}, weapons: map[string]vpkEntry{}}
	out, ranks, shots := sets.entries, sets.ranks, sets.shots
	small := map[string]bool{} // the screenshot kept is the 360p one
	for {
		ext, err := str()
		if err != nil || ext == "" {
			return sets, err
		}
		for {
			dir, err := str()
			if err != nil {
				return iconSets{}, err
			}
			if dir == "" {
				break
			}
			for {
				name, err := str()
				if err != nil {
					return iconSets{}, err
				}
				if name == "" {
					break
				}
				if p+18 > len(tree) {
					return iconSets{}, io.ErrUnexpectedEOF
				}
				// CRC (4), preload size (2), archive (2), offset (4), length (4), terminator (2).
				preload := int(binary.LittleEndian.Uint16(tree[p+4:]))
				e := vpkEntry{
					archive: binary.LittleEndian.Uint16(tree[p+6:]),
					offset:  binary.LittleEndian.Uint32(tree[p+8:]),
					length:  binary.LittleEndian.Uint32(tree[p+12:]),
				}
				p += 18
				if p+preload > len(tree) {
					return iconSets{}, io.ErrUnexpectedEOF
				}
				keep := func(into map[string]vpkEntry, key string) {
					e.preload = tree[p : p+preload : p+preload]
					if e.archive == archiveInDir {
						e.offset += headerSize + head.TreeSize
					}
					into[key] = e
				}
				switch {
				case ext == "vtex_c" && strings.HasSuffix(name, "_png") && (dir == shotDir+"/360p" || dir == shotDir+"/720p"):
					// 360p is plenty for a card's header; 720p only for maps without one.
					m := strings.TrimSuffix(name, "_png")
					if dir == shotDir+"/360p" || !small[m] {
						keep(shots, m)
						small[m] = dir == shotDir+"/360p"
					}
				case ext != "vsvg_c":
				case dir == iconDir && strings.HasPrefix(name, "map_icon_"):
					keep(out, strings.TrimPrefix(name, "map_icon_"))
				case dir == rankDir:
					keep(ranks, name)
				case dir == premierDir && strings.HasPrefix(name, premierPrefix):
					keep(ranks, name)
				case dir == weaponDir:
					keep(sets.weapons, name)
				case uiIcons[dir+"/"+name] != "":
					keep(sets.weapons, uiIcons[dir+"/"+name])
				}
				p += preload
			}
		}
	}
}

// maxIconSize guards against a damaged directory asking for a huge read; the largest badge is
// about 330 KB.
const maxIconSize = 4 << 20

func readEntry(csgo, dirFile string, e vpkEntry) ([]byte, error) {
	if e.length > maxIconSize {
		return nil, ErrNoMapIcon
	}
	path := dirFile
	if e.archive != archiveInDir {
		path = filepath.Join(csgo, fmt.Sprintf("pak01_%03d.vpk", e.archive))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, e.length)
	if _, err := f.ReadAt(data, int64(e.offset)); err != nil {
		return nil, err
	}
	return append(append([]byte{}, e.preload...), data...), nil
}

// svgStart finds the document after a DATA block's short header, or -1. The header has a checksum,
// where any byte can be a "<" (Wingman's icon has one), so the tag has to follow.
func svgStart(block []byte) int {
	for at := 0; at <= 16 && at < len(block); at++ {
		for _, tag := range []string{"<svg", "<?xml", "<!"} {
			if bytes.HasPrefix(block[at:], []byte(tag)) {
				return at
			}
		}
	}
	return -1
}

// svgFromResource takes the SVG out of a compiled Source 2 resource: its DATA block holds the SVG
// text after a short header.
func svgFromResource(res []byte) ([]byte, error) {
	if len(res) < 16 {
		return nil, ErrNoMapIcon
	}
	blockOffset := binary.LittleEndian.Uint32(res[8:])
	blockCount := binary.LittleEndian.Uint32(res[12:])
	for i := uint32(0); i < blockCount && i < 64; i++ {
		p := 8 + int(blockOffset) + int(i)*12
		if p < 0 || p+12 > len(res) {
			break
		}
		if string(res[p:p+4]) != "DATA" {
			continue
		}
		start := p + 4 + int(binary.LittleEndian.Uint32(res[p+4:]))
		end := start + int(binary.LittleEndian.Uint32(res[p+8:]))
		if start < 0 || end > len(res) || start > end {
			break
		}
		block := res[start:end]
		at := svgStart(block)
		if at < 0 {
			break
		}
		svg := bytes.TrimRight(block[at:], "\x00")
		if !bytes.Contains(svg, []byte("<svg")) {
			break
		}
		return svg, nil
	}
	return nil, ErrNoMapIcon
}
