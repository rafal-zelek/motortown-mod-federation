// Package runtimevendor supplies pinned external dependencies for the game runtime.
package runtimevendor

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe"
	"github.com/rafal-zelek/motortown-mod-federation/runtime"
)

const (
	Version       = "4.0.0"
	SourceURL     = "https://github.com/UE4SS-RE/RE-UE4SS/releases/download/v4.0.0/UE4SS_v4.0.0.zip"
	ArchiveSHA256 = "251ad0d1381a241750e036f5918cbf2b5d7ec58ebc608cb2dd09d459d0c81e45"
	Win64Path     = "MotorTown/Binaries/Win64"
	archiveSize   = 8758673
)

// ownProxies are the loaders that Federation builds itself. The official one,
// officialProxy, comes from the UE4SS archive.
var ownProxies = map[string][]byte{"version.dll": runtime.ServerProxy}

const officialProxy = "dwmapi.dll"

// ArchiveSize is the exact size of the pinned archive.
const ArchiveSize = archiveSize

type pinnedFile struct {
	name, hash string
	size       int64
}

// These hashes are for the specific files used from the verified release archive.
var pinnedFiles = []pinnedFile{
	{officialProxy, "21fafb3e49958e2b16721d57d5c1af3efcaaae6d91a430bb6124a67e80f5fb42", 279552},
	{"ue4ss/UE4SS.dll", "3843d81a8280096b0de3c750eebf15507e374c250dc551cbf07e7be7acc1e2ba", 20713984},
	{"ue4ss/LICENSE", "99e1d8f8b7cb68e8b2313380ae3b0c8115e39dfbc443fcf21fd67ab74ce1d57e", 1085},
	{"ue4ss/UE4SS_SDK_Backends/UE4SS.json", "6b8c1725ff59a318b812d5952f63107778b4ceb22b882b297a3666ee9e06c8ff", 8032},
}

// Overrides for UE4SS's built-in patterns; signatures/README.md says why there
// are none now.
//
//go:embed signatures
var signatures embed.FS

// Files obtains verified host files with names relative to the game root.
// A complete installation of the pinned files can serve offline. An explicit
// archive path is always verified before use. The target, client or dedicated,
// decides the loader. The installer owns shared INI and mod registration entries
// separately.
func Files(ctx context.Context, target, targetRoot, localZIP string) (map[string][]byte, error) {
	program, pinned, err := filesOf(target)
	if err != nil {
		return nil, err
	}
	proxy, own := ownProxies[program.Loader]
	existing, err := installedFiles(targetRoot, pinned)
	if err != nil {
		return nil, err
	}
	if localZIP != "" || len(existing) != len(pinned) {
		var raw []byte
		if localZIP != "" {
			raw, err = readLocalArchive(localZIP)
		} else {
			raw, err = downloadArchive(ctx)
		}
		if err != nil {
			return nil, err
		}
		existing, err = extractArchive(raw, pinned)
		if err != nil {
			return nil, err
		}
	}
	if own {
		existing[path.Join(Win64Path, program.Loader)] = proxy
	}
	entries, err := signatures.ReadDir("signatures")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if path.Ext(entry.Name()) != ".lua" {
			continue
		}
		data, err := signatures.ReadFile("signatures/" + entry.Name())
		if err != nil {
			return nil, err
		}
		existing[path.Join(Win64Path, "ue4ss/UE4SS_Signatures", entry.Name())] = data
	}
	return existing, nil
}

// filesOf returns the program of a target and the archive files it needs.
func filesOf(target string) (gameexe.Program, []pinnedFile, error) {
	program, err := gameexe.For(target)
	if err != nil {
		return program, nil, err
	}
	if _, own := ownProxies[program.Loader]; own {
		return program, slices.DeleteFunc(slices.Clone(pinnedFiles), func(file pinnedFile) bool { return file.name == officialProxy }), nil
	}
	if program.Loader != officialProxy {
		return program, nil, fmt.Errorf("no loader %s for target %q", program.Loader, target)
	}
	return program, pinnedFiles, nil
}

// Paths lists the files that Files returns, relative to the game root.
func Paths(target string) ([]string, error) {
	program, pinned, err := filesOf(target)
	if err != nil {
		return nil, err
	}
	paths := []string{path.Join(Win64Path, program.Loader)}
	for _, file := range pinned {
		if name := path.Join(Win64Path, file.name); name != paths[0] {
			paths = append(paths, name)
		}
	}
	entries, err := signatures.ReadDir("signatures")
	for _, entry := range entries {
		if path.Ext(entry.Name()) == ".lua" {
			paths = append(paths, path.Join(Win64Path, "ue4ss/UE4SS_Signatures", entry.Name()))
		}
	}
	return paths, err
}

// Installed reports whether the target already holds every pinned file, so that
// Files needs no archive.
func Installed(target, targetRoot string) bool {
	_, pinned, err := filesOf(target)
	if err != nil {
		return false
	}
	existing, err := installedFiles(targetRoot, pinned)
	return err == nil && len(existing) == len(pinned)
}

// CheckArchive refuses a local file that is not the pinned UE4SS archive.
func CheckArchive(filename string) error {
	_, err := readLocalArchive(filename)
	return err
}

func installedFiles(targetRoot string, pinnedFiles []pinnedFile) (map[string][]byte, error) {
	result := make(map[string][]byte, len(pinnedFiles))
	if targetRoot == "" {
		return result, nil
	}
	root, err := os.OpenRoot(targetRoot)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, pinned := range pinnedFiles {
		name := path.Join(Win64Path, pinned.name)
		info, err := root.Lstat(filepath.FromSlash(name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() != pinned.size {
			return nil, installedMismatch(name)
		}
		f, err := root.Open(filepath.FromSlash(name))
		if err != nil {
			return nil, err
		}
		actual, err := f.Stat()
		if err != nil || !os.SameFile(info, actual) {
			f.Close()
			return nil, installedMismatch(name)
		}
		data, err := readPinned(f, pinned.size, pinned.hash)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", installedMismatch(name), err)
		}
		result[name] = data
	}
	return result, nil
}

func installedMismatch(name string) error {
	return fmt.Errorf("existing %s does not match pinned UE4SS %s; use a clean game root or move the existing UE4SS installation before installing the shared runtime", name, Version)
}

func readLocalArchive(filename string) ([]byte, error) {
	info, err := os.Stat(filename)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != archiveSize {
		return nil, fmt.Errorf("local archive %s does not match pinned UE4SS %s", filename, Version)
	}
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, fmt.Errorf("local UE4SS archive %s changed before verification", filename)
	}
	data, err := readPinned(f, archiveSize, ArchiveSHA256)
	if err != nil {
		return nil, fmt.Errorf("verify local UE4SS archive %s: %w", filename, err)
	}
	return data, nil
}

func downloadArchive(ctx context.Context) ([]byte, error) {
	client := &http.Client{Timeout: time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return fmt.Errorf("invalid redirect from UE4SS release URL")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, SourceURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download pinned UE4SS %s (or set MTMOD_UE4SS_ARCHIVE to the pinned local release ZIP): %w", Version, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download pinned UE4SS %s: HTTP %s (or set MTMOD_UE4SS_ARCHIVE to the pinned local release ZIP)", Version, resp.Status)
	}
	data, err := readPinned(resp.Body, archiveSize, ArchiveSHA256)
	if err != nil {
		return nil, fmt.Errorf("verify downloaded UE4SS %s: %w", Version, err)
	}
	return data, nil
}

func extractArchive(raw []byte, pinnedFiles []pinnedFile) (map[string][]byte, error) {
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, err
	}
	result := make(map[string][]byte, len(pinnedFiles))
	for _, pinned := range pinnedFiles {
		f, err := reader.Open(pinned.name)
		if err != nil {
			return nil, fmt.Errorf("read UE4SS archive entry %s: %w", pinned.name, err)
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != pinned.size {
			f.Close()
			return nil, fmt.Errorf("invalid UE4SS archive entry %s", pinned.name)
		}
		data, err := readPinned(f, pinned.size, pinned.hash)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("verify UE4SS archive entry %s: %w", pinned.name, err)
		}
		result[path.Join(Win64Path, pinned.name)] = data
	}
	return result, nil
}

func readPinned(r io.Reader, size int64, wantHash string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, size+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != size || fmt.Sprintf("%x", sha256.Sum256(data)) != wantHash {
		return nil, fmt.Errorf("size or SHA-256 mismatch (expected %d bytes and SHA-256 %s)", size, wantHash)
	}
	return data, nil
}
