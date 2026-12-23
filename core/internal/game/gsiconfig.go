package game

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ConfigName is the GSI config the daemon puts in CS2's cfg folder: the only file it writes into
// the game folder.
const ConfigName = "gamestate_integration_topfrag_stats.cfg"

// oldConfigName is what it was up to 0.9.1: removed when the new one is written, or CS2 would send
// every event twice.
const oldConfigName = "gamestate_integration_tfparser.cfg"

// GSIPath is the daemon's endpoint for CS2's events.
const GSIPath = "/gsi"

// NewToken makes the secret CS2 sends with every event; events without it are rejected.
func NewToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// configText asks CS2 for what the daemon uses: the map's phase tells a match from the
// menu, round and player data feed the provisional summary. The heartbeat makes a silent GSI
// detectable.
func configText(port int, token string) string {
	return fmt.Sprintf(`"TopFrag Stats"
{
	"uri"       "http://127.0.0.1:%d%s"
	"timeout"   "5.0"
	"buffer"    "0.1"
	"throttle"  "0.5"
	"heartbeat" "%d"
	"auth"
	{
		"token" "%s"
	}
	"data"
	{
		"provider"           "1"
		"map"                "1"
		"round"              "1"
		"player_id"          "1"
		"player_state"       "1"
		"player_match_stats" "1"
	}
}
`, port, GSIPath, int(Heartbeat.Seconds()), token)
}

// ConfigStatus says whether the config in csgo/cfg is there and current.
type ConfigStatus int

const (
	ConfigMissing ConfigStatus = iota
	ConfigCurrent
	// There, but with another port or token (or not ours to read): rewritten by WriteConfig.
	ConfigOutdated
)

func CheckConfig(csgo string, port int, token string) ConfigStatus {
	data, err := os.ReadFile(filepath.Join(csgo, "cfg", ConfigName))
	if errors.Is(err, fs.ErrNotExist) {
		return ConfigMissing
	}
	if err != nil || string(data) != configText(port, token) {
		return ConfigOutdated
	}
	return ConfigCurrent
}

// WriteConfig creates or rewrites the config. CS2 reads it when it starts.
func WriteConfig(csgo string, port int, token string) error {
	dir := filepath.Join(csgo, "cfg")
	tmp, err := os.CreateTemp(dir, ".topfrag-stats-*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.WriteString(configText(port, token))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(dir, ConfigName))
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return removeFile(filepath.Join(dir, oldConfigName))
}

// RemoveConfig deletes the config, e.g. when the user turns the integration off.
func RemoveConfig(csgo string) error {
	return errors.Join(removeFile(filepath.Join(csgo, "cfg", ConfigName)), removeFile(filepath.Join(csgo, "cfg", oldConfigName)))
}

func removeFile(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
