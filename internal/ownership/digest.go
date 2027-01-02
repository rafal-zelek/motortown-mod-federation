package ownership

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Digest identifies one package's claims: each path, kind and key, with the
// hash of its file or owned value. INI keys enter in their exact spelling,
// which UE4SS matches.
func Digest(claims []Claim) string {
	entries := make([][4]string, 0, len(claims))
	for _, claim := range claims {
		key := claim.Key
		if claim.Kind == INIKeys {
			key = claim.Spelling
		}
		hash := claim.SHA256
		if claim.Kind == Directory {
			hash = ""
		}
		entries = append(entries, [4]string{claim.Path, claim.Kind, key, hash})
	}
	slices.SortFunc(entries, func(a, b [4]string) int { return slices.Compare(a[:], b[:]) })
	data, _ := json.Marshal(entries) // strings always encode
	return Hash(data)
}

// TreeDigest is Digest of what the target holds at those claims. The recorded
// hashes play no part, so it can be compared with a digest kept elsewhere.
func TreeDigest(root string, claims []Claim) (string, error) {
	found := slices.Clone(claims)
	for i := range found {
		claim := &found[i]
		path, err := SafePath(root, claim.Path)
		if err != nil {
			return "", err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if claim.Kind == Directory {
			if !info.IsDir() {
				return "", fmt.Errorf("expected a directory at %q", claim.Path)
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("unexpected file type at %q", claim.Path)
		}
		if claim.Kind == File {
			if claim.SHA256, err = HashFile(path); err != nil {
				return "", err
			}
			continue
		}
		if info.Size() > 16<<20 {
			return "", fmt.Errorf("shared file %q too large", claim.Path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		doc, err := ParseShared(claim.Kind, data)
		if err != nil {
			return "", err
		}
		value, exists, err := doc.Get(claim.Key)
		if err != nil {
			return "", err
		}
		if !exists {
			return "", fmt.Errorf("missing %q in %q", claim.Key, claim.Path)
		}
		claim.SHA256 = Hash(value)
		if claim.Kind == INIKeys {
			if claim.Spelling, err = doc.writtenINIKey(claim.Key); err != nil {
				return "", err
			}
		}
	}
	return Digest(found), nil
}

// writtenINIKey returns the "section\nkey" spelling found in the document.
func (doc *SharedFile) writtenINIKey(key string) (string, error) {
	index, _, err := doc.iniLocation(key)
	if err != nil {
		return "", err
	}
	if index < 0 {
		return "", fmt.Errorf("missing INI key %q", key)
	}
	section := ""
	for _, line := range doc.lines[:index] {
		if _, name, isSection := iniToken(line); isSection {
			section = name
		}
	}
	name, _, _ := iniToken(doc.lines[index])
	return section + "\n" + name, nil
}

// Unowned lists what a claimed directory holds beyond the claimed files and
// folders without files. An install refuses to replace such a directory. The Lua host's
// copies of a DLL do not count.
func Unowned(root string, claims []Claim) ([]string, error) {
	var unowned []string
	for _, directory := range claims {
		if directory.Kind != Directory {
			continue
		}
		owned := make(map[string]bool) // true for the parents of owned files
		for _, claim := range claims {
			if claim.Kind != File || claim.Package != directory.Package || !strings.HasPrefix(claim.Path, directory.Path+"/") {
				continue
			}
			owned[claim.Path] = false
			for parent := claim.Path[:strings.LastIndexByte(claim.Path, '/')]; parent != directory.Path; parent = parent[:strings.LastIndexByte(parent, '/')] {
				owned[parent] = true
			}
		}
		target, err := SafePath(root, directory.Path)
		if err != nil {
			return nil, err
		}
		if info, err := os.Lstat(target); os.IsNotExist(err) || err == nil && !info.IsDir() {
			continue // Drift reports it.
		} else if err != nil {
			return nil, err
		}
		err = filepath.WalkDir(target, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || name == target {
				return err
			}
			relative, err := filepath.Rel(target, name)
			if err != nil {
				return err
			}
			path := directory.Path + "/" + filepath.ToSlash(relative)
			parent, known := owned[path]
			if entry.IsDir() {
				if known && parent {
					return nil
				}
				if empty, err := HasNoFiles(name); err != nil {
					return err
				} else if !empty {
					unowned = append(unowned, path)
				}
				return filepath.SkipDir
			}
			// A claimed file of the wrong type is Drift's to report.
			if parent || !known && !(entry.Type().IsRegular() && NativeCopy(path)) {
				unowned = append(unowned, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return unowned, nil
}

// HasNoFiles reports whether a directory holds nothing but directories. Such a
// folder can come with a package and has nothing to lose.
func HasNoFiles(directory string) (bool, error) {
	empty := true
	err := filepath.WalkDir(directory, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			empty = false
			return filepath.SkipAll
		}
		return err
	})
	return empty, err
}
