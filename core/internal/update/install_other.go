//go:build !windows

package update

import "errors"

// CanInstall is false: Linux copies are updated by hand or by the package manager.
func CanInstall() bool { return false }

// Install isn't available here.
func Install(string) error { return errors.New("this copy can't update itself") }
