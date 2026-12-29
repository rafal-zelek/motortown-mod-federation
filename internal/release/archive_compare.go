package release

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
)

// Compare package entries and executable modes, independent of ZIP timestamps.
func equivalentPackageArchives(a, b string) (bool, error) {
	left, err := zip.OpenReader(a)
	if err != nil {
		return false, err
	}
	defer left.Close()
	right, err := zip.OpenReader(b)
	if err != nil {
		return false, err
	}
	defer right.Close()
	if len(left.File) != len(right.File) {
		return false, nil
	}
	entries := make(map[string]*zip.File, len(left.File))
	for _, f := range left.File {
		if _, ok := entries[f.Name]; ok {
			return false, fmt.Errorf("duplicate package entry %q", f.Name)
		}
		entries[f.Name] = f
	}
	for _, f := range right.File {
		other, ok := entries[f.Name]
		if !ok || f.Mode() != other.Mode() || f.UncompressedSize64 != other.UncompressedSize64 {
			return false, nil
		}
		delete(entries, f.Name)
		x, err := zipEntryHash(f)
		if err != nil {
			return false, err
		}
		y, err := zipEntryHash(other)
		if err != nil {
			return false, err
		}
		if !bytes.Equal(x, y) {
			return false, nil
		}
	}
	return len(entries) == 0, nil
}
func zipEntryHash(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	h := sha256.New()
	if _, err = io.Copy(h, r); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}
