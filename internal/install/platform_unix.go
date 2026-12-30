//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package install

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func lockFile(file *os.File) error {
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return fmt.Errorf("lock target %q: %w", file.Name(), err)
	}
	return nil
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func renamePath(source, target string) error { return os.Rename(source, target) }

func privateControl(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode().Perm()&0077 != 0 || uint32(stat.Uid) != uint32(os.Geteuid()) {
		return fmt.Errorf("transaction directory %q must be private and owned by the current user", path)
	}
	return nil
}

func makePrivateDir(path string) error { return os.Mkdir(path, 0700) }

// Unix replaces a file under a program that has it open.
var inUse = func(string) bool { return false }
