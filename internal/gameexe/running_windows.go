package gameexe

import (
	"errors"
	"path"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Running reports whether any process runs this program, from whatever folder:
// its path cannot always be read, and a game started elsewhere is no reason to
// change files under it.
func (p Program) Running() (bool, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), path.Base(p.Path)) {
			return true, nil
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return false, nil
	}
	return false, err
}
