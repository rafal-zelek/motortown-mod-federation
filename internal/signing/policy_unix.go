//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package signing

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockPolicyFile(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

func syncPolicyDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
