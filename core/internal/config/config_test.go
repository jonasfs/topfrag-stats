package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDataDirKeepsTheOldFolder(t *testing.T) {
	parent := t.TempDir()
	current, old := filepath.Join(parent, "new"), filepath.Join(parent, "old")
	check := func(when, want string) {
		t.Helper()
		if got := currentOrOld(parent, "new", "old"); got != want {
			t.Errorf("%s: %s, want %s", when, got, want)
		}
	}
	check("first install", current)
	os.Mkdir(old, 0o700)
	check("installed before the rename", old)
	os.Mkdir(current, 0o700)
	check("an empty new folder", old)
	os.WriteFile(filepath.Join(current, DBName), nil, 0o600)
	check("a library in the new folder", current)
}
