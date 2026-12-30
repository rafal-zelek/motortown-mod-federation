package archive

import (
	"archive/zip"
	"errors"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// nativeExtensions are names that Windows, the game or a plugin loader runs as a
// program of its own.
var nativeExtensions = []string{".dll", ".exe", ".sys", ".asi", ".com", ".scr", ".cpl", ".ocx", ".drv", ".efi", ".msi"}

// NativeName reports whether a file with this name is program code for Windows.
func NativeName(name string) bool {
	return slices.Contains(nativeExtensions, strings.ToLower(path.Ext(name)))
}

// NativeContent reports whether data starts like a program or a library for
// Windows, whatever the file is called.
func NativeContent(data io.Reader) (bool, error) {
	var magic [2]byte
	_, err := io.ReadFull(data, magic[:])
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return false, nil
	}
	return string(magic[:]) == "MZ", err
}

// HasNativeCode reports whether a package holds program code and not only
// scripts and data. It is the one answer to that question: it looks at the names
// that files get in the game folder, at those in the archive, and at the start of
// every file.
func HasNativeCode(reader *zip.Reader, pkg manifest.PackageManifest) (bool, error) {
	for _, mapping := range pkg.ManagedPaths {
		if NativeName(mapping.Target) {
			return true, nil
		}
	}
	for _, file := range reader.File {
		if strings.HasSuffix(file.Name, "/") {
			continue
		}
		if NativeName(file.Name) {
			return true, nil
		}
		content, err := file.Open()
		if err != nil {
			return false, err
		}
		native, err := NativeContent(content)
		content.Close()
		if native || err != nil {
			return native, err
		}
	}
	return false, nil
}
