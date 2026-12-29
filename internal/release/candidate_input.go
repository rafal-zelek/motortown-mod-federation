package release

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// ExtractCandidateInput recovers the exact build inputs from a verified
// declarative package. It does not interpret other files in the package ZIP.
func ExtractCandidateInput(directory string, verified Verified, packagePath, packageID, output string) (manifest.ReleaseArtifact, error) {
	var selected manifest.ReleaseArtifact
	for _, artifact := range verified.Root.Artifacts {
		if artifact.PackagePath == packagePath && artifact.PackageID == packageID {
			if selected.Asset != "" {
				return selected, errors.New("duplicate candidate package identity")
			}
			selected = artifact
		}
	}
	if selected.Asset == "" {
		return selected, fmt.Errorf("candidate does not contain package %s at %s", packageID, packagePath)
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return selected, err
		}
		return selected, fmt.Errorf("candidate input destination already exists: %s", output)
	}
	input, err := zip.OpenReader(filepath.Join(directory, selected.Asset))
	if err != nil {
		return selected, err
	}
	defer input.Close()
	if err := archive.ValidateEntries(&input.Reader); err != nil {
		return selected, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(output), ".mtmod-candidate-input-*")
	if err != nil {
		return selected, err
	}
	defer os.RemoveAll(stage)
	var count int
	var size uint64
	for _, member := range input.File {
		name, match := strings.CutPrefix(member.Name, "payload/")
		if !match || name == "" {
			continue
		}
		if strings.HasSuffix(name, "/") {
			path := filepath.Join(stage, filepath.FromSlash(strings.TrimSuffix(name, "/")))
			if err := os.MkdirAll(path, 0755); err != nil {
				return selected, err
			}
			if err := os.Chmod(path, member.Mode().Perm()); err != nil {
				return selected, err
			}
			continue
		}
		count++
		if count > 10000 || member.UncompressedSize64 > 1<<30-size {
			return selected, errors.New("candidate payload exceeds extraction limits")
		}
		size += member.UncompressedSize64
		path := filepath.Join(stage, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return selected, err
		}
		body, err := member.Open()
		if err != nil {
			return selected, err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, member.Mode().Perm())
		if err != nil {
			body.Close()
			return selected, err
		}
		written, copyErr := io.Copy(file, io.LimitReader(body, int64(member.UncompressedSize64)+1))
		closeErr := errors.Join(file.Close(), body.Close())
		if err := errors.Join(copyErr, closeErr); err != nil {
			return selected, err
		}
		if uint64(written) != member.UncompressedSize64 {
			return selected, fmt.Errorf("candidate payload member %s differs from ZIP size", name)
		}
		if err := os.Chmod(path, member.Mode().Perm()); err != nil {
			return selected, err
		}
	}
	if count == 0 {
		return selected, errors.New("candidate has no declarative payload files")
	}
	if err := os.Rename(stage, output); err != nil {
		return selected, err
	}
	return selected, nil
}
