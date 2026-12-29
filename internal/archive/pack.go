package archive

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

type PackSpec struct {
	Root         string
	ManifestFile string
	ManifestPath string
	Output       string
	Epoch        time.Time
	Executables  []string
}

type ArchiveInfo struct {
	SHA256 string
	Size   int64
}

func Epoch() (time.Time, error) {
	if value, ok := os.LookupEnv("SOURCE_DATE_EPOCH"); ok {
		seconds, err := strconv.ParseInt(value, 10, 64)
		if err != nil || seconds < 0 {
			return time.Time{}, fmt.Errorf("invalid SOURCE_DATE_EPOCH %q", value)
		}
		return time.Unix(seconds, 0).UTC(), nil
	}
	return time.Time{}, nil
}

func Digest(filename string) (ArchiveInfo, error) {
	file, err := os.Open(filename)
	if err != nil {
		return ArchiveInfo{}, err
	}
	defer file.Close()
	digest := sha256.New()
	size, err := io.Copy(digest, file)
	return ArchiveInfo{fmt.Sprintf("%x", digest.Sum(nil)), size}, err
}

func Pack(root, manifestPath, output string, epoch time.Time) (ArchiveInfo, error) {
	return Build(PackSpec{Root: root, ManifestFile: manifestPath, Output: output, Epoch: epoch})
}

// Within resolves existing symlinks before comparing a path with a directory.
func Within(directory, filename string) (bool, error) {
	root, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return false, err
	}
	candidate, err := filepath.Abs(filename)
	if err != nil {
		return false, err
	}
	var suffix []string
	for {
		resolved, err := filepath.EvalSymlinks(candidate)
		if err == nil {
			candidate = filepath.Join(append([]string{resolved}, suffix...)...)
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(candidate) == candidate {
			return false, err
		}
		if _, lstatErr := os.Lstat(candidate); lstatErr == nil {
			return false, err
		}
		suffix = append([]string{filepath.Base(candidate)}, suffix...)
		candidate = filepath.Dir(candidate)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return false, err
	}
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return false, err
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)), nil
}

type source struct {
	path       string
	directory  bool
	executable bool
}

func Build(spec PackSpec) (ArchiveInfo, error) {
	if spec.ManifestPath == "" {
		spec.ManifestPath = "mod.toml"
	}
	if err := ValidatePath(spec.ManifestPath); err != nil {
		return ArchiveInfo{}, err
	}
	if inside, err := Within(spec.Root, spec.Output); err != nil {
		return ArchiveInfo{}, err
	} else if inside {
		return ArchiveInfo{}, fmt.Errorf("archive output is inside package source root")
	}
	var privateKeyInfo fs.FileInfo
	if key := os.Getenv("MTMOD_SIGNING_KEY_FILE"); key != "" {
		inside, err := Within(spec.Root, key)
		if err != nil {
			return ArchiveInfo{}, err
		}
		if inside {
			return ArchiveInfo{}, fmt.Errorf("signing key is inside the package source root")
		}
		privateKeyInfo, _ = os.Stat(key)
	}
	canonical, err := canonicalManifest(spec.ManifestFile)
	if err != nil {
		return ArchiveInfo{}, err
	}
	manifestFile, err := filepath.Abs(spec.ManifestFile)
	if err != nil {
		return ArchiveInfo{}, err
	}
	root, err := filepath.Abs(spec.Root)
	if err != nil {
		return ArchiveInfo{}, err
	}
	stat, err := os.Lstat(root)
	if err != nil {
		return ArchiveInfo{}, err
	}
	if !stat.IsDir() {
		return ArchiveInfo{}, fmt.Errorf("package source %q must be a directory", root)
	}
	executablePaths := make(map[string]bool, len(spec.Executables))
	for _, name := range spec.Executables {
		if err := ValidatePath(name); err != nil {
			return ArchiveInfo{}, err
		}
		if name == spec.ManifestPath || executablePaths[name] {
			return ArchiveInfo{}, fmt.Errorf("invalid or duplicate executable package entry %q", name)
		}
		executablePaths[name] = true
	}

	all := make(entries)
	sources := map[string]source{spec.ManifestPath: {}}
	if err := all.add(spec.ManifestPath, false); err != nil {
		return ArchiveInfo{}, err
	}
	err = filepath.WalkDir(root, func(filename string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if filename == root {
			return nil
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		if privateKeyInfo != nil && os.SameFile(info, privateKeyInfo) {
			return fmt.Errorf("package source includes a signing key")
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("non-regular package source %q", filename)
		}
		if filename == manifestFile {
			return nil
		}
		relative, err := filepath.Rel(root, filename)
		if err != nil {
			return err
		}
		name := norm.NFC.String(filepath.ToSlash(relative))
		if err := all.add(name, info.IsDir()); err != nil {
			return err
		}
		if info.IsDir() {
			name += "/"
		}
		executable := executablePaths[name]
		if !info.IsDir() {
			if executable {
				delete(executablePaths, name)
			} else {
				executable, err = hasShebang(filename)
				if err != nil {
					return err
				}
			}
		}
		sources[name] = source{filename, info.IsDir(), executable}
		return nil
	})
	if err != nil {
		return ArchiveInfo{}, err
	}
	if len(executablePaths) != 0 {
		unmatched := make([]string, 0, len(executablePaths))
		for name := range executablePaths {
			unmatched = append(unmatched, name)
		}
		sort.Strings(unmatched)
		return ArchiveInfo{}, fmt.Errorf("executable package entries must name existing payload files: %q", unmatched)
	}
	if err := os.MkdirAll(filepath.Dir(spec.Output), 0755); err != nil {
		return ArchiveInfo{}, err
	}
	file, err := os.CreateTemp(filepath.Dir(spec.Output), ".mtmod-*.zip")
	if err != nil {
		return ArchiveInfo{}, err
	}
	defer os.Remove(file.Name())
	buildErr := writeZIP(file, sources, canonical, spec.Epoch)
	closeErr := file.Close()
	if buildErr != nil {
		return ArchiveInfo{}, buildErr
	}
	if closeErr != nil {
		return ArchiveInfo{}, closeErr
	}
	packed, err := zip.OpenReader(file.Name())
	if err != nil {
		return ArchiveInfo{}, err
	}
	_, _, validateErr := ReadPackage(&packed.Reader, spec.ManifestPath)
	packed.Close()
	if validateErr != nil {
		return ArchiveInfo{}, validateErr
	}
	if err := os.Chmod(file.Name(), 0644); err != nil {
		return ArchiveInfo{}, err
	}
	info, err := Digest(file.Name())
	if err != nil {
		return ArchiveInfo{}, err
	}
	return info, os.Rename(file.Name(), spec.Output)
}

func hasShebang(filename string) (bool, error) {
	file, err := os.Open(filename)
	if err != nil {
		return false, err
	}
	defer file.Close()
	var prefix [2]byte
	if _, err := io.ReadFull(file, prefix[:]); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return false, nil
		}
		return false, err
	}
	return prefix == [2]byte{'#', '!'}, nil
}

func canonicalManifest(filename string) ([]byte, error) {
	raw, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	return canonicalPackage(raw)
}

func writeZIP(output io.Writer, sources map[string]source, canonical []byte, epoch time.Time) error {
	epoch = epoch.UTC()
	minimum := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
	if epoch.Before(minimum) {
		epoch = minimum
	}
	if epoch.Year() > 2107 {
		return fmt.Errorf("SOURCE_DATE_EPOCH exceeds ZIP timestamp range")
	}
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	writer := zip.NewWriter(output)
	writer.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestCompression)
	})
	for _, name := range names {
		item := sources[name]
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetModTime(epoch)
		header.Modified = time.Time{} // Keep DOS timestamp only, with no extended timestamp.
		mode := fs.FileMode(0644)
		if item.executable {
			mode = 0755
		}
		if item.directory {
			mode = fs.ModeDir | 0755
			header.Method = zip.Store
		}
		header.SetMode(mode)
		entry, err := writer.CreateHeader(header)
		if err != nil {
			return err
		}
		if item.directory {
			continue
		}
		if item.path == "" {
			if _, err := entry.Write(canonical); err != nil {
				return err
			}
			continue
		}
		input, err := os.Open(item.path)
		if err != nil {
			return err
		}
		_, err = io.Copy(entry, input)
		closeErr := input.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return writer.Close()
}

func ReproCheck(spec PackSpec) error {
	firstDir, err := os.MkdirTemp("", "mtmod-repro-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(firstDir)
	secondDir, err := os.MkdirTemp("", "mtmod-repro-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(secondDir)
	first := filepath.Join(firstDir, "package.zip")
	second := filepath.Join(secondDir, "package.zip")
	spec.Output = first
	firstInfo, err := Build(spec)
	if err != nil {
		return err
	}
	spec.Output = second
	secondInfo, err := Build(spec)
	if err != nil {
		return err
	}
	if firstInfo != secondInfo {
		return fmt.Errorf("reproducibility check failed: archive hashes or sizes differ")
	}
	left, err := os.Open(first)
	if err != nil {
		return err
	}
	defer left.Close()
	right, err := os.Open(second)
	if err != nil {
		return err
	}
	defer right.Close()
	var leftBuffer, rightBuffer [64 * 1024]byte
	for {
		leftSize, leftErr := io.ReadFull(left, leftBuffer[:])
		rightSize, rightErr := io.ReadFull(right, rightBuffer[:])
		if leftSize != rightSize || !bytes.Equal(leftBuffer[:leftSize], rightBuffer[:rightSize]) {
			return fmt.Errorf("reproducibility check failed: archive bytes differ")
		}
		if leftErr == nil && rightErr == nil {
			continue
		}
		if (leftErr == io.EOF || leftErr == io.ErrUnexpectedEOF) && leftErr == rightErr {
			return nil
		}
		return fmt.Errorf("compare archives: %v / %v", leftErr, rightErr)
	}
}
