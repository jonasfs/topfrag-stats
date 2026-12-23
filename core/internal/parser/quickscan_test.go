package parser

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRoster checks the quick scan against full parses of the demos under $TFPARSER_TEST_DEMOS:
// it may miss players who joined after the first live round, but never adds anyone.
func TestRoster(t *testing.T) {
	paths, _ := filepath.Glob(filepath.Join(os.Getenv("TFPARSER_TEST_DEMOS"), "*.dem"))
	if len(paths) == 0 {
		t.Skip("set TFPARSER_TEST_DEMOS to a folder of demos to run this test")
	}
	for _, path := range paths {
		players, err := Roster(path)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(path), err)
			continue
		}
		res, err := Parse(path)
		if err != nil {
			t.Fatal(err)
		}
		full := map[uint64]bool{}
		for _, p := range res.GetPlayers() {
			full[p.GetSteamId()] = true
		}
		for _, p := range players {
			if !full[p.SteamID] {
				t.Errorf("%s: %s (%d) isn't in the full parse", filepath.Base(path), p.Name, p.SteamID)
			}
		}
		if len(players) < len(full)-2 {
			t.Errorf("%s: %d players, full parse has %d", filepath.Base(path), len(players), len(full))
		}
	}
}

func TestRosterNotADemo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.dem")
	os.WriteFile(path, []byte("not a demo at all"), 0o644)
	if _, err := Roster(path); err != ErrUnknownFormat {
		t.Errorf("got %v", err)
	}
}
