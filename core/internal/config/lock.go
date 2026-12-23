package config

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrAlreadyRunning means another daemon holds the data folder's lock.
var ErrAlreadyRunning = errors.New("TopFrag Stats' background service is already running for this data folder")

// LockName is the lock file in the data folder.
const LockName = "tfparserd.lock"

// LockDataDir makes this daemon the only one using dataDir until it exits: two windows opening at
// once may both start a daemon, and only one may touch the database. The OS releases the
// lock when the process ends, even after a crash.
func LockDataDir(dataDir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dataDir, LockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
