package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// CanInstall is whether this copy was installed by the installer, so running a new one replaces it.
func CanInstall() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(exe), "Uninstall TopFrag Stats.exe"))
	return err == nil
}

// Install starts the installer, which closes TopFrag Stats, replaces it and opens it again. It goes on
// after this process ends.
func Install(setup string) error {
	cmd := exec.Command(setup, "/S", "/UPDATE")
	cmd.Dir = os.TempDir() // not the folder it replaces
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
