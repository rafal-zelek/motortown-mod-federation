package archive

import (
	"archive/zip"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type entry struct {
	name      string
	directory bool
	explicit  bool
}

type entries map[string]entry

// ValidatePath accepts relative, portable ZIP entry paths without a trailing slash.
func ValidatePath(name string) error {
	return manifest.ValidateRelativePath(name)
}

func (all entries) add(name string, directory bool) error {
	if err := ValidatePath(name); err != nil {
		return err
	}
	fold := cases.Fold()
	explicit := true
	for name != "." {
		key := norm.NFC.String(fold.String(name))
		if old, ok := all[key]; ok {
			if old.name != name || old.directory != directory || (explicit && old.explicit) {
				return fmt.Errorf("duplicate or colliding archive path %q", name)
			}
			explicit = explicit || old.explicit
		}
		all[key] = entry{name, directory, explicit}
		name, directory, explicit = path.Dir(name), true, false
	}
	return nil
}

func ValidateEntries(reader *zip.Reader) error {
	all := make(entries)
	for _, f := range reader.File {
		directory := strings.HasSuffix(f.Name, "/")
		if directory {
			if f.Mode().Type() != fs.ModeDir || f.UncompressedSize64 != 0 {
				return fmt.Errorf("invalid archive directory %q", f.Name)
			}
		} else if !f.Mode().IsRegular() {
			return fmt.Errorf("non-regular archive entry %q", f.Name)
		}
		if err := all.add(strings.TrimSuffix(f.Name, "/"), directory); err != nil {
			return err
		}
	}
	return nil
}
