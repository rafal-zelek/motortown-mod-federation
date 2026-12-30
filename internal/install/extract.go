package install

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

type Target = manifest.Target
type ConfigValues = config.DependencyConfig

type VerifiedArchive struct {
	Manifest manifest.PackageManifest
	Schema   []byte
	Defaults []byte
	path     string
	// data holds the verified bytes themselves, instead of path.
	data     []byte
	artifact manifest.ReleaseArtifact
}

const maxArchiveBytes = 2 << 30
const maxPayloadBytes = 4 << 30
const maxEntries = 100000

// VerifyArchive checks the archive against authenticated release metadata.
func VerifyArchive(path string, artifact manifest.ReleaseArtifact) (VerifiedArchive, error) {
	return verifyArchive(VerifiedArchive{path: path, artifact: artifact})
}

// VerifyArchiveData is VerifyArchive for an archive in memory. An install then
// extracts exactly the bytes that were verified and opens no file again.
func VerifyArchiveData(data []byte, artifact manifest.ReleaseArtifact) (VerifiedArchive, error) {
	return verifyArchive(VerifiedArchive{data: data, artifact: artifact})
}

func verifyArchive(input VerifiedArchive) (VerifiedArchive, error) {
	artifact := input.artifact
	file, reader, err := input.open()
	if err != nil {
		return VerifiedArchive{}, err
	}
	defer file.Close()
	pkg, raw, err := archive.ReadPackage(reader, artifact.ManifestPath)
	if err != nil {
		return VerifiedArchive{}, err
	}
	if pkg.ID != artifact.PackageID || pkg.Version != artifact.Version || int64(len(raw)) != artifact.PackageManifestSize || ownership.Hash(raw) != artifact.PackageManifestSHA256 {
		return VerifiedArchive{}, fmt.Errorf("embedded manifest mismatch for %s", artifact.PackageID)
	}
	inputs, err := archiveInputs(reader, pkg, artifact)
	if err != nil {
		return VerifiedArchive{}, err
	}
	input.Manifest, input.Schema, input.Defaults = pkg, inputs.Schema, inputs.Defaults
	return input, nil
}

func archiveInputs(reader *zip.Reader, pkg manifest.PackageManifest, artifact manifest.ReleaseArtifact) (config.DependencyConfig, error) {
	var inputs config.DependencyConfig
	var err error
	if pkg.Config.Schema != "" {
		inputs.Schema, err = archive.ReadEntry(reader, pkg.Config.Schema)
		if err != nil {
			return inputs, err
		}
		if artifact.ConfigSchema == nil || int64(len(inputs.Schema)) != artifact.ConfigSchema.Size || pkg.Config.SchemaSHA256 != artifact.ConfigSchema.SHA256 || ownership.Hash(inputs.Schema) != artifact.ConfigSchema.SHA256 {
			return inputs, fmt.Errorf("config schema mismatch for %s", pkg.ID)
		}
	} else if artifact.ConfigSchema != nil {
		return inputs, fmt.Errorf("unexpected config schema for %s", pkg.ID)
	}
	if pkg.Config.Defaults != "" {
		inputs.Defaults, err = archive.ReadEntry(reader, pkg.Config.Defaults)
	}
	return inputs, err
}

type archiveFile interface {
	io.ReaderAt
	io.Closer
}

type memoryFile struct{ *bytes.Reader }

func (memoryFile) Close() error { return nil }

func (a VerifiedArchive) open() (archiveFile, *zip.Reader, error) {
	var file archiveFile = memoryFile{bytes.NewReader(a.data)}
	if a.data == nil {
		opened, err := os.Open(a.path)
		if err != nil {
			return nil, nil, err
		}
		file = opened
	}
	reader, err := checkArchive(file, a.artifact)
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, reader, nil
}

func checkArchive(file io.ReaderAt, artifact manifest.ReleaseArtifact) (*zip.Reader, error) {
	regular, size := true, int64(0)
	switch file := file.(type) {
	case memoryFile:
		size = file.Size()
	case *os.File:
		info, err := file.Stat()
		if err != nil {
			return nil, err
		}
		regular, size = info.Mode().IsRegular(), info.Size()
	}
	if !regular || size != artifact.ArchiveSize || size > maxArchiveBytes {
		return nil, fmt.Errorf("archive size/type mismatch for %q", artifact.Asset)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.NewSectionReader(file, 0, size)); err != nil {
		return nil, err
	}
	if hex.EncodeToString(hash.Sum(nil)) != artifact.ArchiveSHA256 {
		return nil, fmt.Errorf("archive digest mismatch for %q", artifact.Asset)
	}
	reader, err := zip.NewReader(file, size)
	if err != nil {
		return nil, err
	}
	if len(reader.File) > maxEntries {
		return nil, fmt.Errorf("archive has too many entries")
	}
	var expanded uint64
	for _, entry := range reader.File {
		if entry.UncompressedSize64 > maxPayloadBytes-expanded {
			return nil, fmt.Errorf("archive exceeds expanded size limit")
		}
		expanded += entry.UncompressedSize64
	}
	return reader, archive.ValidateEntries(reader)
}

func matchSource(entry, mapping string, exclusions []string) (string, bool) {
	relative, inside := strings.CutPrefix(strings.TrimSuffix(entry, "/"), mapping+"/")
	if !inside {
		return "", false
	}
	for _, excluded := range exclusions {
		if entry == excluded || strings.HasPrefix(entry, excluded+"/") {
			return "", false
		}
	}
	return relative, true
}

type Package struct {
	Archive VerifiedArchive
	Config  ConfigValues
	// Dev is the working copy that the package was built from, or empty for a
	// verified one.
	Dev string
	// RepositoryID is the GitHub ID of the repository that attested the package.
	RepositoryID string
	// Runtime marks the installer's own package of UE4SS and the Lua host, which
	// alone may write their files.
	Runtime bool
}
