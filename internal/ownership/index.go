package ownership

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	Directory  = "directory"
	File       = "file"
	INIKeys    = "ini-keys"
	JSONKeys   = "json-keys"
	OwnedLines = "owned-lines"
)

// DataRoot holds one data directory per mod. No package may claim it, its
// content, or a parent that would be replaced or removed with it.
const DataRoot = "mtmod/data"

func claimsData(path, kind string) bool {
	folded := Fold(path)
	if folded == DataRoot || strings.HasPrefix(folded, DataRoot+"/") {
		return true
	}
	return !Shared(kind) && strings.HasPrefix(DataRoot, folded+"/")
}

// ConflictError means that two packages want the same path or setting.
type ConflictError struct {
	Path     string
	Packages []string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("ownership conflict at %q (%s)", e.Path, strings.Join(e.Packages, " and "))
}

type Claim struct {
	Package  string `json:"package"`
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Key      string `json:"key,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Previous []byte `json:"previous"`
	Inserted bool   `json:"inserted,omitempty"`
	// Spelling is an INI claim's "section\nkey" as the package declares it. It
	// only feeds Digest; older mtpm versions must keep reading the index.
	Spelling string `json:"-"`
}

type Index struct {
	ProjectPath   string  `json:"project_path,omitempty"`
	DesiredSHA256 string  `json:"desired_sha256"`
	LockSHA256    string  `json:"lock_sha256"`
	Claims        []Claim `json:"claims"`
	// Replaces keeps each installed package's signed replaces list, so that
	// doctor can check it without the release.
	Replaces map[string][]string `json:"replaces,omitempty"`
	// Dev names the installed packages that come from an author's working copy,
	// with its path. Nothing attests them.
	Dev map[string]string `json:"dev,omitempty"`
	// Repositories has the GitHub ID of the repository that each installed
	// package came from. Another repository may not replace the package.
	Repositories map[string]string `json:"repositories,omitempty"`
}

func Load(path string) (Index, error) {
	var index Index
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return index, nil
	}
	if err != nil {
		return index, err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return index, fmt.Errorf("invalid ownership index at %q", path)
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return index, nil
	}
	if err != nil {
		return index, err
	}
	defer file.Close()
	dec := json.NewDecoder(file)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&index); err != nil {
		return Index{}, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return Index{}, fmt.Errorf("extra data after ownership index")
	}
	return index, CheckConflict(Index{}, index.Claims)
}

func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func Fold(path string) string { return norm.NFC.String(cases.Fold().String(norm.NFC.String(path))) }

func ValidatePath(path string) error {
	if err := manifest.ValidateRelativePath(path); err != nil {
		return err
	}
	for _, part := range strings.Split(path, "/") {
		if strings.HasPrefix(Fold(part), ".mtpm") {
			return fmt.Errorf("reserved install path %q", path)
		}
	}
	return nil
}

func Shared(kind string) bool { return kind == INIKeys || kind == JSONKeys || kind == OwnedLines }

func CheckConflict(index Index, claims []Claim) error {
	type node struct {
		name     string
		claim    *Claim
		children map[string]*node
		keys     map[string]bool
	}
	root := &node{children: make(map[string]*node)}
	all := append(append([]Claim(nil), index.Claims...), claims...)
	// Parents are processed first, so ancestor checks never need to walk a subtree.
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Path == all[j].Path {
			return all[i].Key < all[j].Key
		}
		return all[i].Path < all[j].Path
	})
	for i := range all {
		claim := &all[i]
		if err := ValidatePath(claim.Path); err != nil {
			return err
		}
		if claimsData(claim.Path, claim.Kind) {
			return fmt.Errorf("reserved mod data path %q (%s)", claim.Path, claim.Package)
		}
		if claim.Package == "" || (Shared(claim.Kind) && claim.Key == "") || (!Shared(claim.Kind) && claim.Kind != Directory && claim.Kind != File) {
			return fmt.Errorf("invalid ownership claim for %q", claim.Path)
		}
		conflict := func() error { return &ConflictError{claim.Path, []string{claim.Package}} }
		current := root
		for _, part := range strings.Split(claim.Path, "/") {
			if other := current.claim; other != nil && (other.Kind != Directory || claim.Kind != File || other.Package != claim.Package) {
				return conflict()
			}
			folded := Fold(part)
			next := current.children[folded]
			if next == nil {
				next = &node{name: part, children: make(map[string]*node)}
				current.children[folded] = next
			}
			if next.name != part {
				return conflict()
			}
			current = next
		}
		if current.claim == nil {
			current.claim = claim
			current.keys = make(map[string]bool)
		} else if current.claim.Kind != claim.Kind || !Shared(claim.Kind) {
			return conflict()
		}
		if !Shared(claim.Kind) {
			continue
		}
		key := claim.Key
		if claim.Kind == INIKeys {
			key = Fold(key)
		}
		if current.keys[key] {
			return conflict()
		}
		if claim.Kind == JSONKeys {
			for prefix := key; ; {
				at := strings.LastIndexByte(prefix, '/')
				if at <= 0 {
					break
				}
				prefix = prefix[:at]
				if current.keys[prefix] {
					return conflict()
				}
			}
		}
		current.keys[key] = true
	}
	return nil
}

// SafePath rejects symlinks and spelling aliases in every existing component.
// The caller serializes manager writes and owns the target directory.
func SafePath(root, path string) (string, error) {
	if err := ValidatePath(path); err != nil {
		return "", err
	}
	current := root
	for _, part := range strings.Split(path, "/") {
		entries, err := os.ReadDir(current)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		for _, entry := range entries {
			if Fold(entry.Name()) == Fold(part) && entry.Name() != part {
				return "", fmt.Errorf("case-insensitive collision with %q in %q", entry.Name(), current)
			}
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symlink at %q", current)
		}
	}
	return current, nil
}
