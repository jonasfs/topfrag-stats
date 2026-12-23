package game

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDemoFolders(t *testing.T) {
	root := t.TempDir()
	csgo := filepath.Join(root, "game", "csgo")
	for _, d := range []string{filepath.Join(csgo, "cfg"), filepath.Join(csgo, "replays"), filepath.Join(root, "csgo", "replays")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(csgo, "gameinfo.gi"), nil, 0o644)
	t.Setenv("HOME", t.TempDir()) // no Steam install to find

	got := DemoFolders(root)
	if len(got) != 2 || got[0] != (Folder{filepath.Join(csgo, "replays"), "CS2 replays"}) ||
		got[1] != (Folder{filepath.Join(root, "csgo", "replays"), "CSGO demos"}) {
		t.Errorf("got %+v", got)
	}
	os.RemoveAll(filepath.Join(root, "csgo"))
	if got := DemoFolders(csgo); len(got) != 1 { // game/csgo picked directly; no old folder
		t.Errorf("without CSGO's folder: %+v", got)
	}
	if got := DemoFolders(filepath.Join(root, "nothing")); len(got) != 0 {
		t.Errorf("no install: %+v", got)
	}
}
