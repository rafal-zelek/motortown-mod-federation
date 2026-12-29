package install

import "golang.org/x/sys/unix"

const hasDirectoryExchange = true

func exchangeDirs(source, target string) error {
	return unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, target, unix.RENAME_EXCHANGE)
}
