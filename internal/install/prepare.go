package install

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

type change struct {
	ExpectedSnapshot *string
	ExpectedSHA256   *string
	Path             string
	Source           string
	Data             []byte
	Delete           bool
	Mode             fs.FileMode
}

type binaryPlan struct {
	claim  ownership.Claim
	files  map[string]ownership.Claim
	source string
}

type sharedPlan struct {
	claim    ownership.Claim
	value    []byte
	spelling string // INI only: "section\nkey" as the package declares it
}

type plan struct {
	ctx      context.Context
	root     string
	work     string
	binaries map[string]binaryPlan
	shared   map[string][]sharedPlan
	warnings []string
	// kept lists the changed files a removal leaves behind.
	kept    []string
	changes []change
	// inPlace is explained at Transaction.InPlace.
	inPlace bool
	// operator are the settings and the lock file, which no package may touch.
	operator []string
}

// ModifiedError refuses to overwrite a file or setting that the packages do not
// own, or that changed since they were installed.
type ModifiedError struct {
	Path string
	text string
}

func (e *ModifiedError) Error() string { return e.text }

// Preview is Prepare without a transaction: it writes nothing. The
// metadataPaths are those of Begin.
func Preview(ctx context.Context, target Target, packages []Package, remove []string, index ownership.Index, metadataPaths ...string) (ownership.Index, []string, error) {
	root, err := targetRoot(target)
	if err != nil {
		return ownership.Index{}, nil, err
	}
	p := newPlan(ctx, root, "")
	p.operator = metadataPaths
	return p.prepare(packages, remove, index)
}

func newPlan(ctx context.Context, root, work string) *plan {
	return &plan{ctx: ctx, root: root, work: work, binaries: make(map[string]binaryPlan), shared: make(map[string][]sharedPlan)}
}

func (p *plan) prepare(packages []Package, remove []string, index ownership.Index) (ownership.Index, []string, error) {
	if err := ownership.CheckConflict(ownership.Index{}, index.Claims); err != nil {
		return ownership.Index{}, nil, err
	}
	replacing := make(map[string]bool)
	for _, id := range remove {
		replacing[id] = true
	}
	seen := make(map[string]bool)
	for _, pkg := range packages {
		id := pkg.Archive.artifact.PackageID
		if seen[id] {
			return ownership.Index{}, nil, fmt.Errorf("duplicate install package %q", id)
		}
		seen[id] = true
		replacing[id] = true
	}

	next := index
	next.Claims = nil
	next.Replaces, next.Dev, next.Repositories = nil, nil, nil
	keepReplaces := func(id string, names []string) {
		if len(names) == 0 {
			return
		}
		if next.Replaces == nil {
			next.Replaces = make(map[string][]string)
		}
		next.Replaces[id] = names
	}
	for id, names := range index.Replaces {
		if !replacing[id] {
			keepReplaces(id, names)
		}
	}
	keep := func(kept *map[string]string, id, value string) {
		if value == "" {
			return
		}
		if *kept == nil {
			*kept = make(map[string]string)
		}
		(*kept)[id] = value
	}
	for id, source := range index.Dev {
		if !replacing[id] {
			keep(&next.Dev, id, source)
		}
	}
	for id, repository := range index.Repositories {
		if !replacing[id] {
			keep(&next.Repositories, id, repository)
		}
	}
	for _, pkg := range packages {
		keepReplaces(pkg.Archive.artifact.PackageID, pkg.Archive.Manifest.Replaces)
		keep(&next.Dev, pkg.Archive.artifact.PackageID, pkg.Dev)
		keep(&next.Repositories, pkg.Archive.artifact.PackageID, pkg.RepositoryID)
	}
	for _, claim := range index.Claims {
		if !replacing[claim.Package] {
			next.Claims = append(next.Claims, claim)
		}
	}
	for i, pkg := range packages {
		if err := p.collect(pkg, i); err != nil {
			return ownership.Index{}, nil, err
		}
	}
	var additions []ownership.Claim
	for _, binary := range p.binaries {
		additions = append(additions, binary.claim)
		for _, file := range binary.files {
			if binary.claim.Kind == ownership.Directory {
				additions = append(additions, file)
			}
		}
	}
	for _, group := range p.shared {
		for _, edit := range group {
			additions = append(additions, edit.claim)
		}
	}
	if err := ownership.CheckConflict(next, additions); err != nil {
		return ownership.Index{}, nil, err
	}
	oldRoots := make(map[string]binaryPlan)
	oldShared := make(map[string][]ownership.Claim)
	for _, claim := range index.Claims {
		if !replacing[claim.Package] {
			continue
		}
		if claim.Kind == ownership.Directory {
			oldRoots[claim.Path] = binaryPlan{claim: claim, files: make(map[string]ownership.Claim)}
		}
		if ownership.Shared(claim.Kind) {
			oldShared[claim.Path] = append(oldShared[claim.Path], claim)
		}
	}
	for _, claim := range index.Claims {
		if !replacing[claim.Package] || claim.Kind != ownership.File {
			continue
		}
		root := claim.Path
		for parent := path.Dir(root); parent != "."; parent = path.Dir(parent) {
			if _, exists := oldRoots[parent]; exists {
				root = parent
				break
			}
		}
		if root == claim.Path {
			oldRoots[root] = binaryPlan{claim: claim, files: make(map[string]ownership.Claim)}
		}
		oldRoots[root].files[claim.Path] = claim
	}
	for _, relative := range unionKeys(oldRoots, p.binaries) {
		previous, hadPrevious := oldRoots[relative]
		current, hasCurrent := p.binaries[relative]
		if err := p.reconcileBinary(relative, previous, hadPrevious, current, hasCurrent); err != nil {
			return ownership.Index{}, nil, err
		}
	}
	for _, relative := range unionKeys(oldShared, p.shared) {
		claims, err := p.reconcileShared(relative, oldShared[relative], p.shared[relative])
		if err != nil {
			return ownership.Index{}, nil, err
		}
		next.Claims = append(next.Claims, claims...)
	}
	for _, claim := range additions {
		if !ownership.Shared(claim.Kind) {
			next.Claims = append(next.Claims, claim)
		}
	}
	sort.Slice(next.Claims, func(i, j int) bool {
		if next.Claims[i].Path != next.Claims[j].Path {
			return next.Claims[i].Path < next.Claims[j].Path
		}
		return next.Claims[i].Key < next.Claims[j].Key
	})
	sort.Strings(p.warnings)
	return next, p.warnings, nil
}

func unionKeys[A, B any](a map[string]A, b map[string]B) []string {
	seen := make(map[string]bool, len(a)+len(b))
	for key := range a {
		seen[key] = true
	}
	for key := range b {
		seen[key] = true
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (p *plan) collect(pkg Package, number int) error {
	input := pkg.Archive
	file, reader, err := input.open()
	if err != nil {
		return err
	}
	defer file.Close()
	// Read the manifest again from authenticated bytes so caller mutation cannot
	// introduce an unsigned mapping or config render rule.
	m, raw, err := archive.ReadPackage(reader, input.artifact.ManifestPath)
	if err != nil {
		return err
	}
	if m.ID != input.artifact.PackageID || m.Version != input.artifact.Version || int64(len(raw)) != input.artifact.PackageManifestSize || ownership.Hash(raw) != input.artifact.PackageManifestSHA256 {
		return fmt.Errorf("archive manifest mismatch for %s", input.artifact.PackageID)
	}
	inputs, err := archiveInputs(reader, m, input.artifact)
	if err != nil {
		return err
	}
	inputs.Values, inputs.Features = pkg.Config.Values, pkg.Config.Features
	rendered, err := config.Render(m, inputs, Target{Root: p.root})
	if err != nil {
		return err
	}

	entries := make(map[string]*zip.File, len(reader.File))
	for _, entry := range reader.File {
		entries[entry.Name] = entry
	}

	// Ownership indexes permit same-package file claims beneath their directory
	// claim to track extracted content. Independent mappings may not use that
	// exception because each mapping is staged and replaced as its own unit.
	mapped := make(map[string]bool)
	for _, mapping := range m.ManagedPaths {
		if err := p.checkTerritory(pkg, m.ID, mapping.Target, mapping.Strategy); err != nil {
			return err
		}
		target := ownership.Fold(mapping.Target)
		binary := !ownership.Shared(mapping.Strategy)
		if previousBinary, exists := mapped[target]; exists && (previousBinary || binary) {
			return fmt.Errorf("overlapping managed target %q in %s", mapping.Target, m.ID)
		}
		mapped[target] = binary
	}
	for target := range mapped {
		for parent := path.Dir(target); parent != "."; parent = path.Dir(parent) {
			if _, exists := mapped[parent]; exists {
				return fmt.Errorf("overlapping managed targets %q and %q in %s", parent, target, m.ID)
			}
		}
	}

	edits := make(map[string][]sharedPlan)
	for mappingIndex, mapping := range m.ManagedPaths {
		claim := ownership.Claim{Package: m.ID, Path: mapping.Target, Kind: mapping.Strategy}
		switch mapping.Strategy {
		case ownership.Directory, ownership.File:
			if other, exists := p.binaries[mapping.Target]; exists {
				return &ownership.ConflictError{Path: mapping.Target, Packages: []string{m.ID, other.claim.Package}}
			}
			binary := binaryPlan{claim: claim, files: make(map[string]ownership.Claim)}
			if p.work != "" {
				binary.source = filepath.Join(p.work, fmt.Sprintf("package-%d-mapping-%d", number, mappingIndex))
			}
			if mapping.Strategy == ownership.File {
				if entries[mapping.Source] == nil {
					return fmt.Errorf("missing file %q", mapping.Source)
				}
				digest, err := p.extract(entries[mapping.Source], binary.source)
				if err != nil {
					return err
				}
				binary.claim.SHA256 = digest
				binary.files[mapping.Target] = binary.claim
			} else {
				if binary.source != "" {
					if err := os.Mkdir(binary.source, 0755); err != nil {
						return err
					}
				}
				for _, entry := range reader.File {
					relative, included := matchSource(entry.Name, mapping.Source, mapping.Exclude)
					if !included {
						continue
					}
					destination := mapping.Target + "/" + relative
					if err := p.checkTerritory(pkg, m.ID, destination, ownership.File); err != nil {
						return err
					}
					var output string
					if binary.source != "" {
						output = filepath.Join(binary.source, filepath.FromSlash(relative))
					}
					if strings.HasSuffix(entry.Name, "/") {
						if output != "" {
							if err := os.MkdirAll(output, 0755); err != nil {
								return err
							}
						}
						continue
					}
					digest, err := p.extract(entry, output)
					if err != nil {
						return err
					}
					binary.files[destination] = ownership.Claim{Package: m.ID, Path: destination, Kind: ownership.File, SHA256: digest}
				}
			}
			p.binaries[mapping.Target] = binary
		case ownership.OwnedLines, ownership.INIKeys, ownership.JSONKeys:
			data, err := archive.ReadEntry(reader, mapping.Source)
			if err != nil {
				return err
			}
			doc, err := ownership.ParseShared(mapping.Strategy, data)
			if err != nil {
				return err
			}
			keys := mapping.Keys
			if mapping.Strategy == ownership.OwnedLines {
				keys = mapping.Lines
			}
			for _, declared := range keys {
				entry := claim
				entry.Key = declared
				switch mapping.Strategy {
				case ownership.INIKeys:
					entry.Key, err = doc.FindINIKey(declared)
					if err != nil {
						return err
					}
				case ownership.JSONKeys:
					entry.Key = config.JSONKey(declared)
				}
				value, exists, err := doc.Get(entry.Key)
				if err != nil {
					return err
				}
				if !exists {
					return fmt.Errorf("missing declared %s value %q in %s", mapping.Strategy, declared, mapping.Source)
				}
				edits[mapping.Target] = append(edits[mapping.Target], sharedPlan{claim: entry, value: value, spelling: doc.Spelling(entry.Key)})
			}
		default:
			return fmt.Errorf("unsupported install strategy %q", mapping.Strategy)
		}
	}
	for _, file := range rendered {
		for _, renderedEdit := range file.Edits {
			matched := false
			for i, declared := range edits[file.Path] {
				if declared.claim.Kind == file.Kind && declared.claim.Key == renderedEdit.Key {
					edits[file.Path][i].value = renderedEdit.Value
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("render for %q key %q lacks a declared ownership mapping", file.Path, renderedEdit.Key)
			}
		}
	}
	for path, group := range edits {
		p.shared[path] = append(p.shared[path], group...)
	}
	// Detect an archive modified in place while it was being read.
	_, err = checkArchive(file, input.artifact)
	return err
}

// checkTerritory refuses a path that the package may not write.
func (p *plan) checkTerritory(pkg Package, id, path, kind string) error {
	check := ownership.ValidatePath(path)
	if !pkg.Runtime {
		check = ownership.Territory(id, path, kind)
	}
	if check != nil {
		return check
	}
	target := filepath.Join(p.root, filepath.FromSlash(path))
	folded := ownership.Fold(target)
	info, statErr := os.Stat(target)
	for _, file := range p.operator {
		names := []string{file}
		// The settings may be named through a link that the target is not.
		if folder, err := filepath.EvalSymlinks(filepath.Dir(file)); err == nil {
			names = append(names, filepath.Join(folder, filepath.Base(file)))
		}
		if real, err := filepath.EvalSymlinks(file); err == nil {
			names = append(names, real)
		}
		same := false
		for _, name := range names {
			name = ownership.Fold(name)
			same = same || name == folded || !ownership.Shared(kind) && strings.HasPrefix(name, folded+string(filepath.Separator))
		}
		if other, err := os.Stat(file); err == nil && statErr == nil {
			same = same || os.SameFile(info, other)
		}
		if same {
			return &ownership.TerritoryError{Package: id, Path: path, Owner: "the operator (" + filepath.Base(file) + ")"}
		}
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}

func (p *plan) extract(entry *zip.File, target string) (string, error) {
	input, err := entry.Open()
	if err != nil {
		return "", err
	}
	defer input.Close()
	h := sha256.New()
	var output io.Writer = h
	var file *os.File
	if target != "" {
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return "", err
		}
		mode := fs.FileMode(0644)
		if entry.Mode().Perm()&0111 != 0 {
			mode = 0755
		}
		file, err = os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return "", err
		}
		defer file.Close()
		output = io.MultiWriter(file, h)
	}
	read, err := io.Copy(output, io.LimitReader(contextReader{p.ctx, input}, int64(entry.UncompressedSize64)+1))
	if err != nil {
		return "", err
	}
	if read != int64(entry.UncompressedSize64) {
		return "", fmt.Errorf("invalid uncompressed size for %q", entry.Name)
	}
	if file != nil {
		if err := file.Close(); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// A snapshot also covers unowned additions, file modes, and empty directories, but not
// the copies that the Lua host makes of a DLL.
func snapshotPath(path string) (string, error) {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	hash := sha256.New()
	err := filepath.WalkDir(path, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() && ownership.NativeCopy(current) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(path, current)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%q %d ", relative, info.Mode())
		switch {
		case info.IsDir():
			return nil
		case info.Mode().IsRegular():
			digest, err := ownership.HashFile(current)
			if err != nil {
				return err
			}
			fmt.Fprint(hash, digest)
			return nil
		default:
			return fmt.Errorf("special file inside binary target %q", current)
		}
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (p *plan) reconcileBinary(relative string, previous binaryPlan, hadPrevious bool, current binaryPlan, hasCurrent bool) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	target, err := ownership.SafePath(p.root, relative)
	if err != nil {
		return err
	}
	info, err := os.Lstat(target)
	if p.inPlace && err == nil && info.IsDir() && hadPrevious && hasCurrent &&
		previous.claim.Kind == ownership.Directory && current.claim.Kind == ownership.Directory {
		return p.reconcileFiles(relative, previous, current)
	}
	missing := os.IsNotExist(err)
	if err != nil && !missing {
		return err
	}
	snapshot, err := snapshotPath(target)
	if err != nil {
		return err
	}
	if !missing {
		if !hadPrevious {
			return &ModifiedError{relative, fmt.Sprintf("refusing to overwrite unowned path %q", relative)}
		}
		if previous.claim.Kind == ownership.File {
			modified := !info.Mode().IsRegular()
			if !modified {
				digest, err := ownership.HashFile(target)
				if err != nil {
					return err
				}
				modified = digest != previous.claim.SHA256
			}
			if modified {
				return p.keep(relative, hasCurrent)
			}
		} else {
			if !info.IsDir() {
				return p.keep(relative, hasCurrent)
			}
			return p.reconcileDirectory(target, previous, current, hasCurrent, snapshot)
		}
	}
	if hasCurrent {
		p.changes = append(p.changes, change{Path: target, Source: current.source, ExpectedSnapshot: &snapshot})
		return nil
	}
	if !missing {
		p.changes = append(p.changes, change{Path: target, Delete: true, ExpectedSnapshot: &snapshot})
	}
	return nil
}

func (p *plan) keep(relative string, replacing bool) error {
	if replacing {
		return &ModifiedError{relative, fmt.Sprintf("refusing to overwrite modified or unowned file %q", relative)}
	}
	p.kept = append(p.kept, relative)
	p.warnings = append(p.warnings, "kept modified or unowned file "+relative)
	return nil
}

func (p *plan) reconcileDirectory(target string, previous, current binaryPlan, replacing bool, snapshot string) error {
	var keep []string
	var keepDirs []string
	ownedDirs := make(map[string]bool)
	for file := range previous.files {
		for parent := path.Dir(file); parent != previous.claim.Path; parent = path.Dir(parent) {
			ownedDirs[parent] = true
		}
	}

	err := filepath.WalkDir(target, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if file == target {
			return nil
		}
		rel, err := filepath.Rel(target, file)
		if err != nil {
			return err
		}
		claimPath := previous.claim.Path + "/" + filepath.ToSlash(rel)
		if entry.IsDir() {
			if !ownedDirs[claimPath] {
				if replacing {
					if empty, err := ownership.HasNoFiles(file); err != nil {
						return err
					} else if empty {
						return filepath.SkipDir
					}
				}
				if err := p.keep(claimPath, replacing); err != nil {
					return err
				}
				keepDirs = append(keepDirs, file)
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			// Leave the entire directory intact when it contains a special entry.
			return fmt.Errorf("special file inside owned root %q", claimPath)
		}
		claim, owned := previous.files[claimPath]
		if !owned && ownership.NativeCopy(claimPath) {
			return nil
		}
		if owned {
			digest, err := ownership.HashFile(file)
			if err != nil {
				return err
			}
			if digest == claim.SHA256 {
				return nil
			}
		}
		if err := p.keep(claimPath, replacing); err != nil {
			return err
		}
		keep = append(keep, file)
		return nil
	})
	if err != nil {
		return err
	}
	if replacing {
		// Windows cannot move a directory while the game has a DLL in it loaded.
		if current.source != "" {
			if wanted, err := snapshotPath(current.source); err != nil {
				return err
			} else if wanted == snapshot {
				return nil
			}
		}
		p.changes = append(p.changes, change{Path: target, Source: current.source, ExpectedSnapshot: &snapshot})
		return nil
	}
	if len(keep)+len(keepDirs) == 0 {
		p.changes = append(p.changes, change{Path: target, Delete: true, ExpectedSnapshot: &snapshot})
		return nil
	}
	if p.work == "" {
		return nil
	}
	stage, err := os.MkdirTemp(p.work, "preserved-")
	if err != nil {
		return err
	}
	for _, file := range append(keep, keepDirs...) {
		rel, err := filepath.Rel(target, file)
		if err != nil {
			return err
		}
		output := filepath.Join(stage, rel)
		if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
			return err
		}
		if err := copyPath(p.ctx, file, output); err != nil {
			return err
		}
	}
	rootInfo, err := os.Stat(target)
	if err != nil {
		return err
	}
	if err := os.Chmod(stage, rootInfo.Mode().Perm()); err != nil {
		return err
	}
	p.changes = append(p.changes, change{Path: target, Source: stage, ExpectedSnapshot: &snapshot})
	return nil
}

// InUseError means that another program, such as the game, keeps a file open
// that has to change.
type InUseError struct{ Path string }

func (e *InUseError) Error() string { return e.Path + " is in use by another program" }

// reconcileFiles updates an owned directory file by file. Files that nobody
// owns stay, unless the package brings one with the same name.
func (p *plan) reconcileFiles(relative string, previous, current binaryPlan) error {
	for _, name := range unionKeys(previous.files, current.files) {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		target, err := ownership.SafePath(p.root, name)
		if err != nil {
			return err
		}
		old, owned := previous.files[name]
		wanted, wants := current.files[name]
		info, err := os.Lstat(target)
		exists := err == nil
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		digest := ""
		if exists && info.Mode().IsRegular() {
			if digest, err = ownership.HashFile(target); err != nil {
				return err
			}
			if wants && digest == wanted.SHA256 {
				continue
			}
		}
		if exists && (!owned || digest != old.SHA256) {
			return p.keep(name, true)
		}
		if exists && inUse(target) {
			return &InUseError{name}
		}
		snapshot, err := snapshotPath(target)
		if err != nil {
			return err
		}
		item := change{Path: target, Delete: !wants, ExpectedSnapshot: &snapshot}
		if wants {
			item.Source = filepath.Join(current.source, filepath.FromSlash(strings.TrimPrefix(name, relative+"/")))
		} else if !exists {
			continue
		}
		p.changes = append(p.changes, item)
	}
	return nil
}

func (p *plan) reconcileShared(relative string, old []ownership.Claim, edits []sharedPlan) ([]ownership.Claim, error) {
	target, err := ownership.SafePath(p.root, relative)
	if err != nil {
		return nil, err
	}
	kind := ""
	if len(old) > 0 {
		kind = old[0].Kind
	}
	if len(edits) > 0 {
		if kind != "" && edits[0].claim.Kind != kind {
			return nil, fmt.Errorf("cannot change shared strategy at %q", relative)
		}
		kind = edits[0].claim.Kind
	}
	var original []byte
	var mode fs.FileMode = 0644
	info, err := os.Lstat(target)
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() > 16<<20 {
			return nil, fmt.Errorf("invalid shared file %q", relative)
		}
		original, err = os.ReadFile(target)
		if err != nil {
			return nil, err
		}
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	doc, err := ownership.ParseShared(kind, original)
	if err != nil {
		return nil, fmt.Errorf("parse %q: %w", relative, err)
	}
	modified := make(map[string]bool)
	changed := false
	for _, edit := range edits {
		if edit.spelling != "" {
			doc.Spell(edit.spelling)
		}
	}
	for _, claim := range old {
		value, exists, err := doc.Get(claim.Key)
		if err != nil {
			return nil, err
		}
		if !exists || ownership.Hash(value) != claim.SHA256 {
			modified[claim.Key] = true
			p.warnings = append(p.warnings, "kept changed setting "+relative+" "+claim.Key)
			continue
		}
		if claim.Inserted || claim.Previous != nil {
			if err := doc.Set(claim.Key, claim.Previous, !claim.Inserted); err != nil {
				return nil, err
			}
			changed = true
		}
	}
	result := make([]ownership.Claim, 0, len(edits))
	for _, edit := range edits {
		claim := edit.claim
		if modified[claim.Key] {
			return nil, &ModifiedError{relative, fmt.Sprintf("refusing to overwrite modified setting %q in %q", claim.Key, relative)}
		}
		previous, exists, err := doc.Get(claim.Key)
		if err != nil {
			return nil, err
		}
		if !exists || !bytes.Equal(previous, edit.value) {
			claim.Inserted = !exists
			if exists {
				claim.Previous = append([]byte{}, previous...)
			}
		}
		// An equal INI value may still be spelled so that its reader ignores it.
		if edit.spelling != "" || !exists || !bytes.Equal(previous, edit.value) {
			if err := doc.Set(claim.Key, edit.value, true); err != nil {
				return nil, err
			}
			changed = true
		}
		claim.SHA256 = ownership.Hash(edit.value)
		claim.Spelling = edit.spelling
		result = append(result, claim)
	}
	if changed {
		data, err := doc.Bytes()
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(original, data) {
			expected := ""
			if info != nil {
				expected = ownership.Hash(original)
			}
			// A shared file that only ever held the removed settings goes too.
			remove := len(edits) == 0 && len(modified) == 0 && !slices.ContainsFunc(old, func(claim ownership.Claim) bool { return !claim.Inserted }) && doc.Empty()
			if remove {
				data = nil
			}
			p.changes = append(p.changes, change{Path: target, Data: data, Delete: remove, Mode: mode, ExpectedSHA256: &expected})
		}
	}
	return result, nil
}
