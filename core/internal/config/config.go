// Package config holds the daemon's fixed defaults and where it keeps its files.
package config

import (
	"os"
	"path/filepath"
	"runtime"
)

// DefaultPort is the fixed localhost port UIs and the CS2 GSI config use.
const DefaultPort = 47610

// Version is set at build time with -ldflags "-X topfrag.org/tfparser/core/internal/config.Version=...".
var Version = "dev"

// DBName is the library's file in the data folder.
const DBName = "tfparser.db"

// DataDir returns the folder for the database, backups and caches: %LOCALAPPDATA%\TopFrag Stats on
// Windows, $XDG_DATA_HOME/topfrag-stats (~/.local/share/topfrag-stats) elsewhere. The app was called
// TFParser up to 0.9.1: a folder from then stays in use where it is.
func DataDir() (string, error) {
	if runtime.GOOS == "windows" {
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return currentOrOld(dir, "TopFrag Stats", "TFParser"), nil
		}
	}
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		return currentOrOld(dir, "topfrag-stats", "tfparser"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return currentOrOld(filepath.Join(home, ".local", "share"), "topfrag-stats", "tfparser"), nil
}

// currentOrOld is parent/name, or parent/old when that folder exists and the new one has no library.
func currentOrOld(parent, name, old string) string {
	dir, oldDir := filepath.Join(parent, name), filepath.Join(parent, old)
	if _, err := os.Stat(filepath.Join(dir, DBName)); err == nil {
		return dir
	}
	if st, err := os.Stat(oldDir); err == nil && st.IsDir() {
		return oldDir
	}
	return dir
}
