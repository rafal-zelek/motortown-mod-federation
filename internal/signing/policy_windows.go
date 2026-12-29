package signing

import (
	"os"

	"golang.org/x/sys/windows"
)

func lockPolicyFile(file *os.File) error {
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}

// Windows provides no ordinary flushable directory handle.
func syncPolicyDirectory(path string) error {
	_, err := os.Stat(path)
	return err
}
