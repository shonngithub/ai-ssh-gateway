//go:build windows

package gateway

import (
	"os"

	"golang.org/x/sys/windows"
)

func lockFile(file *os.File) error {
	var region windows.Overlapped
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &region)
}
