package release

import (
	"archive/zip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

// These match the installer's maximum size of one input ZIP, expanded payload and entry count.
const (
	recipeMaxZIP     = 2 << 30
	recipeMaxPayload = 4 << 30
	recipeMaxEntries = 100000
)

type recipeInputs struct {
	workspace      string
	excludedOutput string
	local, input   *os.Root
	key            fs.FileInfo
	archives       map[string]*recipeZIP
	usedInput      map[string]bool
	executables    map[string]bool
	materials      map[string]string
	stagedBytes    int64
}
type recipeZIP struct {
	file    *os.File
	members map[string]*zip.File
	used    map[string]bool
}

func openRecipeInputs(recipeDir, inputDir, workspace, output, keyFile string, materials map[string]string) (*recipeInputs, error) {
	src := &recipeInputs{workspace: workspace, archives: make(map[string]*recipeZIP), usedInput: make(map[string]bool), materials: materials}
	var err error
	keyFile, err = signingKeyFile(keyFile)
	if err != nil {
		return nil, err
	}
	if keyFile != "" {
		src.key, err = os.Stat(keyFile)
		if err != nil {
			return nil, err
		}
	}
	src.local, err = os.OpenRoot(recipeDir)
	if err != nil {
		return nil, err
	}
	src.input, err = os.OpenRoot(inputDir)
	if err != nil {
		src.local.Close()
		return nil, err
	}
	// A generated directory can live under the supplied build directory. We only
	// exclude the selected output if it contains the release file set; other files
	// at such a path are ordinary inputs and still require an explicit mapping.
	if rel, err := filepath.Rel(inputDir, output); err == nil && rel != "." && filepath.IsLocal(rel) {
		name := filepath.ToSlash(rel)
		if generatedRelease(src.input.FS(), name) {
			src.excludedOutput = name
		}
	}
	if inside, err := archive.Within(inputDir, workspace); err != nil || inside {
		src.close()
		return nil, fmt.Errorf("temporary workspace must be outside the build inputs; set TMPDIR accordingly")
	}
	return src, nil
}

func generatedRelease(tree fs.FS, dir string) bool {
	for _, name := range []string{RootName, RegistryName, ChecksumsName} {
		st, err := fs.Stat(tree, path.Join(dir, name))
		if err != nil || !st.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func (src *recipeInputs) close() {
	for _, a := range src.archives {
		a.file.Close()
	}
	src.input.Close()
	src.local.Close()
}

func (src *recipeInputs) regular(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	info, err := root.Lstat(filepath.FromSlash(name))
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("non-regular input %q", name)
	}
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, nil, err
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || src.key != nil && os.SameFile(src.key, actual) {
		f.Close()
		return nil, nil, fmt.Errorf("input %q changed or is a signing key", name)
	}
	return f, actual, nil
}

func (src *recipeInputs) remember(name, hash string) error {
	uri := "file:" + name
	if earlier, ok := src.materials[uri]; ok && earlier != hash {
		return fmt.Errorf("conflicting release input name %q", name)
	}
	src.materials[uri] = hash
	return nil
}

func (src *recipeInputs) zip(name string) (*recipeZIP, error) {
	if cached := src.archives[name]; cached != nil {
		return cached, nil
	}
	if err := archive.ValidatePath(name); err != nil {
		return nil, err
	}
	input, info, err := src.regular(src.input, name)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	if info.Size() > recipeMaxZIP {
		return nil, fmt.Errorf("ZIP %q exceeds size limit", name)
	}
	// Hash and retain the same stream. A concurrent rewrite of the source cannot
	// cause the provenance and the bytes used by different package mappings to diverge.
	f, err := os.CreateTemp(src.workspace, "source-*.zip")
	if err != nil {
		return nil, err
	}
	a := &recipeZIP{file: f, members: make(map[string]*zip.File), used: make(map[string]bool)}
	src.archives[name] = a
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(input, info.Size()+1))
	if err != nil {
		return nil, err
	}
	if n != info.Size() {
		return nil, fmt.Errorf("input ZIP %q changed size", name)
	}
	reader, err := zip.NewReader(f, n)
	if err != nil {
		return nil, err
	}
	if len(reader.File) > recipeMaxEntries {
		return nil, fmt.Errorf("ZIP %q exceeds entry limit", name)
	}
	if err := archive.ValidateEntries(reader); err != nil {
		return nil, err
	}
	var size uint64
	for _, z := range reader.File {
		if z.UncompressedSize64 > recipeMaxPayload-size {
			return nil, fmt.Errorf("ZIP %q exceeds expanded size limit", name)
		}
		size += z.UncompressedSize64
		if !z.FileInfo().IsDir() {
			a.members[z.Name] = z
		}
	}
	if err := src.remember(name, fmt.Sprintf("%x", hash.Sum(nil))); err != nil {
		return nil, err
	}
	src.usedInput[name] = true
	return a, nil
}

type selectedFile struct {
	name       string
	directory  bool
	executable bool
	size       int64
	open       func() (io.ReadCloser, error)
}

func (src *recipeInputs) selectFiles(input, source string, preserveDirectories bool) ([]selectedFile, error) {
	if source != "." {
		if err := archive.ValidatePath(source); err != nil {
			return nil, err
		}
	}
	var selected []selectedFile
	if input != "" && input != "." {
		a, err := src.zip(input)
		if err != nil {
			return nil, err
		}
		for name, entry := range a.members {
			if source != "." && name != source && !strings.HasPrefix(name, source+"/") {
				continue
			}
			selected = append(selected, selectedFile{name: name, executable: entry.Mode().Perm()&0111 != 0, size: int64(entry.UncompressedSize64), open: entry.Open})
			a.used[name] = true
		}
	} else {
		root := src.local
		if input == "." {
			root = src.input
		}
		err := fs.WalkDir(root.FS(), source, func(name string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if name != "." {
				if err := archive.ValidatePath(name); err != nil {
					return err
				}
			}
			if root == src.input && name == src.excludedOutput {
				return fs.SkipDir
			}
			if len(selected) >= recipeMaxEntries {
				return fmt.Errorf("source %q exceeds entry limit", source)
			}
			if d.IsDir() {
				if generatedRelease(root.FS(), name) {
					return fmt.Errorf("build input %q contains a previous mtmod release", name)
				}
				if preserveDirectories && name != "." {
					selected = append(selected, selectedFile{name: name, directory: true})
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("non-regular source %q", name)
			}
			executable := info.Mode().Perm()&0111 != 0
			if root == src.input && src.executables != nil {
				executable = src.executables[name]
			}
			selected = append(selected, selectedFile{name: name, executable: executable, size: info.Size(), open: func() (io.ReadCloser, error) {
				f, _, err := src.regular(root, name)
				return f, err
			}})
			if input == "." {
				src.usedInput[name] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no files match source %q in %q", source, input)
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].name < selected[j].name })
	return selected, nil
}

func copySelected(f selectedFile, dest io.Writer) (string, error) {
	if f.size < 0 || f.size > recipeMaxPayload {
		return "", fmt.Errorf("file %q exceeds payload size limit", f.name)
	}
	in, err := f.open()
	if err != nil {
		return "", err
	}
	defer in.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(dest, hash), io.LimitReader(in, f.size+1))
	if err != nil {
		return "", err
	}
	if n != f.size {
		return "", fmt.Errorf("input %q size changed", f.name)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func (src *recipeInputs) stageFiles(mappings []recipeFile, root string) ([]string, error) {
	if len(mappings) == 0 {
		return nil, errors.New("package has no declared files")
	}
	var executables []string
	spellings := make(map[string]string)
	for _, mapping := range mappings {
		source := strings.TrimSuffix(mapping.Source, "/")
		if source == "" {
			return nil, errors.New("package file needs a source")
		}
		target := strings.TrimSuffix(fallback(mapping.Target, source), "/")
		if target != "." {
			if err := archive.ValidatePath(target); err != nil {
				return nil, err
			}
		}
		selected, err := src.selectFiles(mapping.Input, source, mapping.preserveDirectories)
		if err != nil {
			return nil, err
		}
		hashes := make([]string, len(selected))
		for i, entry := range selected {
			remainder := strings.TrimPrefix(entry.name, source)
			if source == "." {
				remainder = entry.name
			}
			name := path.Join(target, strings.TrimPrefix(remainder, "/"))
			if err := archive.ValidatePath(name); err != nil {
				return nil, err
			}
			// A case-insensitive staging filesystem can merge two differently spelled
			// destination directories before the ordinary archive validator sees them.
			for prefix := name; prefix != "."; prefix = path.Dir(prefix) {
				key := ownership.Fold(prefix)
				if previous := spellings[key]; previous != "" && previous != prefix {
					return nil, fmt.Errorf("colliding destination paths %q and %q", previous, prefix)
				}
				spellings[key] = prefix
			}
			out := filepath.Join(root, filepath.FromSlash(name))
			if entry.directory {
				if err := os.MkdirAll(out, 0700); err != nil {
					return nil, err
				}
				continue
			}
			if entry.size < 0 || entry.size > recipeMaxPayload-src.stagedBytes {
				return nil, fmt.Errorf("materialized packages exceed size limit")
			}
			src.stagedBytes += entry.size
			if err := os.MkdirAll(filepath.Dir(out), 0700); err != nil {
				return nil, err
			}
			f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return nil, err
			}
			hash, err := copySelected(entry, f)
			if err = errors.Join(err, f.Close()); err != nil {
				return nil, err
			}
			hashes[i] = hash
			if entry.executable {
				executables = append(executables, name)
			}
			if mapping.Input == "" || mapping.Input == "." {
				if err := src.remember(entry.name, hash); err != nil {
					return nil, err
				}
			}
		}
		for _, other := range mapping.AlsoFrom {
			if other == "" || other == "." || other == mapping.Input {
				return nil, fmt.Errorf("also_from must name a different input ZIP")
			}
			files, err := src.selectFiles(other, source, false)
			if err != nil {
				return nil, err
			}
			if len(files) != len(selected) {
				return nil, fmt.Errorf("shared source %q differs in %s", source, other)
			}
			for i, entry := range files {
				if entry.name != selected[i].name || entry.size != selected[i].size || entry.executable != selected[i].executable {
					return nil, fmt.Errorf("shared source %q differs in %s", source, other)
				}
				hash, err := copySelected(entry, io.Discard)
				if err != nil {
					return nil, err
				}
				if hash != hashes[i] {
					return nil, fmt.Errorf("shared source %q differs in %s", entry.name, other)
				}
			}
		}
	}
	return executables, nil
}

func (src *recipeInputs) checkUsed(ignore map[string][]string) error {
	for archiveName, names := range ignore {
		a := src.archives[archiveName]
		if a == nil {
			return fmt.Errorf("ignore_members names unused archive %q", archiveName)
		}
		for _, name := range names {
			if a.members[name] == nil || a.used[name] {
				return fmt.Errorf("missing or already selected ignored member %s!/%s", archiveName, name)
			}
			a.used[name] = true
		}
	}
	for name, a := range src.archives {
		for member := range a.members {
			if !a.used[member] {
				return fmt.Errorf("undeclared archive member %s!/%s", name, member)
			}
		}
	}
	return fs.WalkDir(src.input.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && name == src.excludedOutput {
			return fs.SkipDir
		}
		if !d.IsDir() && !src.usedInput[name] {
			return fmt.Errorf("undeclared bundle input %q", name)
		}
		return nil
	})
}
