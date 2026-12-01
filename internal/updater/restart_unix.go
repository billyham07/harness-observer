//go:build !windows

package updater

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// RelaunchSelf replaces the current Unix process image in-place with the newly
// installed executable using execve, keeping the same PID and terminal.
func RelaunchSelf(exePath string, args []string) error {
	argv := append([]string{exePath}, args...)
	if err := syscall.Exec(exePath, argv, os.Environ()); err != nil {
		return fmt.Errorf("exec %s: %w", exePath, err)
	}
	return nil
}

// CleanupOldFiles removes any leftover .old files next to the running binary.
func CleanupOldFiles() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	cleanupOldFilesFor(exe)
}
