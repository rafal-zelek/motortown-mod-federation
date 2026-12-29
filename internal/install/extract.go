package install

import (
	"archive/zip"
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
	artifact manifest.ReleaseArtifact
}

const maxArchiveBytes = 2 << 30
const maxPayloadBytes = 4 << 30
const maxEntries = 100000

// VerifyArchive checks the archive against authenticated release metadata.
func VerifyArchive(path string, artifact manifest.ReleaseArtifact) (VerifiedArchive, error) {
	file, reader, err := openArchive(path, artifact)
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
	return VerifiedArchive{Manifest: pkg, Schema: inputs.Schema, Defaults: inputs.Defaults, path: path, artifact: artifact}, nil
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
			return inputs, fmt.Errorf("signed config schema mismatch for %s", pkg.ID)
		}
	} else if artifact.ConfigSchema != nil {
		return inputs, fmt.Errorf("unexpected signed config schema for %s", pkg.ID)
	}
	if pkg.Config.Defaults != "" {
		inputs.Defaults, err = archive.ReadEntry(reader, pkg.Config.Defaults)
	}
	return inputs, err
}

func openArchive(path string, artifact manifest.ReleaseArtifact) (*os.File, *zip.Reader, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	reader, err := checkArchive(file, artifact)
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, reader, nil
}

func checkArchive(file *os.File, artifact manifest.ReleaseArtifact) (*zip.Reader, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != artifact.ArchiveSize || info.Size() > maxArchiveBytes {
		return nil, fmt.Errorf("archive size/type mismatch for %q", file.Name())
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.NewSectionReader(file, 0, info.Size())); err != nil {
		return nil, err
	}
	if hex.EncodeToString(hash.Sum(nil)) != artifact.ArchiveSHA256 {
		return nil, fmt.Errorf("archive digest mismatch for %q", file.Name())
	}
	reader, err := zip.NewReader(file, info.Size())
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
}
