//go:build windows

package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

const createNewProcessGroup = 0x00000200

// RelaunchSelf starts the newly installed executable as an independent process
// on Windows so the current process can exit immediately and release any file
// or port locks.
func RelaunchSelf(exePath string, args []string) error {
	cmd := exec.Command(exePath, args...)
	cmd.Dir = filepath.Dir(exePath)
	cmd.Env = os.Environ()
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("relaunch %s: %w", exePath, err)
	}
	return nil
}

// CleanupOldFiles removes leftover .old files renamed aside during a prior
// Windows self-update. If the old process is still exiting, one delayed retry
// runs in the background.
func CleanupOldFiles() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	pending := cleanupOldFilesFor(exe)
	if len(pending) > 0 {
		go func(paths []string) {
			time.Sleep(2 * time.Second)
			for _, p := range paths {
				_ = os.Remove(p)
			}
		}(pending)
	}
}
