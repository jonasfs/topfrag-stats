package game

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// ErrNotFound means no CS2 install was found; the user can pick the folder.
var ErrNotFound = errors.New("CS2 not found")

// csgoDir is where a Steam library keeps CS2's game files.
var csgoDir = filepath.Join("steamapps", "common", "Counter-Strike Global Offensive", "game", "csgo")

// FindCS2 returns CS2's game/csgo folder (with cfg and replays): the folder the user picked if
// any, otherwise the one found in Steam's libraries.
func FindCS2(picked string) (string, error) {
	if picked != "" {
		dir := picked
		// Accept the install's top folder or game/csgo itself.
		if isCSGO(filepath.Join(dir, "game", "csgo")) {
			dir = filepath.Join(dir, "game", "csgo")
		}
		if !isCSGO(dir) {
			return "", ErrNotFound
		}
		return dir, nil
	}
	for _, root := range steamRoots() {
		for _, lib := range libraries(root) {
			if dir := filepath.Join(lib, csgoDir); isCSGO(dir) {
				return dir, nil
			}
		}
	}
	return "", ErrNotFound
}

// isCSGO reports whether dir looks like CS2's game/csgo folder.
func isCSGO(dir string) bool {
	if info, err := os.Stat(filepath.Join(dir, "cfg")); err != nil || !info.IsDir() {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, "gameinfo.gi"))
	return err == nil
}

// libraries lists a Steam install's library folders from steamapps/libraryfolders.vdf; the
// install itself is always one.
func libraries(root string) []string {
	out := []string{root}
	data, err := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"))
	if err != nil {
		return out
	}
	doc, err := parseVDF(string(data))
	if err != nil {
		return out
	}
	folders := doc.child("libraryfolders")
	if folders == nil {
		return out
	}
	for _, f := range folders.children {
		if p := f.child("path"); p != nil && p.value != "" && filepath.Clean(p.value) != filepath.Clean(root) {
			out = append(out, p.value)
		}
	}
	return out
}

// steamRoots are the places Steam is usually installed; on Windows the registry comes first.
func steamRoots() []string {
	var roots []string
	if runtime.GOOS == "windows" {
		roots = append(roots, registrySteamPath()...)
		roots = append(roots, `C:\Program Files (x86)\Steam`, `C:\Program Files\Steam`)
		return roots
	}
	home, _ := os.UserHomeDir()
	return append(roots,
		filepath.Join(home, ".steam", "steam"),
		filepath.Join(home, ".local", "share", "Steam"),
		filepath.Join(home, ".var", "app", "com.valvesoftware.Steam", ".local", "share", "Steam"), // Flatpak
	)
}

// ClientVersion reads CS2's client version from game/csgo/steam.inf ("ClientVersion=2000943"),
// 0 if it can't.
func ClientVersion(csgo string) uint32 {
	data, err := os.ReadFile(filepath.Join(csgo, "steam.inf"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "ClientVersion="); ok {
			n, err := strconv.ParseUint(v, 10, 32)
			if err == nil {
				return uint32(n)
			}
		}
	}
	return 0
}
