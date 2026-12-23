package config

import (
	"errors"
	"testing"
)

func TestLockDataDir(t *testing.T) {
	dir := t.TempDir()
	f, err := LockDataDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockDataDir(dir); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("second lock: %v, want ErrAlreadyRunning", err)
	}
	f.Close()
	g, err := LockDataDir(dir)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	g.Close()
}
