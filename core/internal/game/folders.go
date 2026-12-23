package game

import (
	"os"
	"path/filepath"
)

// Folder is a demo folder found on this PC, for the setup wizard's suggestions.
type Folder struct {
	Path  string
	Label string
}

// legacyDir is where a Steam library keeps CSGO's files (before CS2, or the csgo_legacy branch).
var legacyDir = filepath.Join("steamapps", "common", "Counter-Strike Global Offensive", "csgo")

// DemoFolders finds the folders where the games keep downloaded demos: CS2's replays (from the
// folder the user picked, or Steam's libraries) and the old CSGO replays folder. Only folders that
// exist are returned, each once.
func DemoFolders(picked string) []Folder {
	var out []Folder
	add := func(path, label string) {
		path = filepath.Clean(path)
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			return
		}
		for _, f := range out {
			if SamePath(f.Path, path) {
				return
			}
		}
		out = append(out, Folder{path, label})
	}
	if dir, err := FindCS2(picked); err == nil {
		add(filepath.Join(dir, "replays"), "CS2 replays")
		// The install's top folder holds the old CSGO layout next to game/.
		add(filepath.Join(filepath.Dir(filepath.Dir(dir)), "csgo", "replays"), "CSGO demos")
	}
	for _, root := range steamRoots() {
		for _, lib := range libraries(root) {
			add(filepath.Join(lib, csgoDir, "replays"), "CS2 replays")
			add(filepath.Join(lib, legacyDir, "replays"), "CSGO demos")
		}
	}
	return out
}
