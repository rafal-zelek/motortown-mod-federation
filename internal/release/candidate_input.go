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
// It also returns the files the ZIP marks executable, for
// RecipeOptions.InputExecutables: not every filesystem can record that bit.
func ExtractCandidateInput(directory string, verified Verified, packagePath, packageID, output string) (manifest.ReleaseArtifact, map[string]bool, error) {
	var selected manifest.ReleaseArtifact
	for _, artifact := range verified.Root.Artifacts {
		if artifact.PackagePath == packagePath && artifact.PackageID == packageID {
			if selected.Asset != "" {
				return selected, nil, errors.New("duplicate candidate package identity")
			}
			selected = artifact
		}
	}
	if selected.Asset == "" {
		return selected, nil, fmt.Errorf("candidate does not contain package %s at %s", packageID, packagePath)
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return selected, nil, err
		}
		return selected, nil, fmt.Errorf("candidate input destination already exists: %s", output)
	}
	input, err := zip.OpenReader(filepath.Join(directory, selected.Asset))
	if err != nil {
		return selected, nil, err
	}
	defer input.Close()
	if err := archive.ValidateEntries(&input.Reader); err != nil {
		return selected, nil, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(output), ".mtmod-candidate-input-*")
	if err != nil {
		return selected, nil, err
	}
	defer os.RemoveAll(stage)
	var count int
	var size uint64
	executables := make(map[string]bool)
	for _, member := range input.File {
		name, match := strings.CutPrefix(member.Name, "payload/")
		if !match || name == "" {
			continue
		}
		// This signed member is generated from the release identity. The
		// next channel generates its own descriptor for the new version.
		if name == runtimeDescriptor {
			continue
		}
		if strings.HasSuffix(name, "/") {
			path := filepath.Join(stage, filepath.FromSlash(strings.TrimSuffix(name, "/")))
			if err := os.MkdirAll(path, 0755); err != nil {
				return selected, nil, err
			}
			if err := os.Chmod(path, member.Mode().Perm()); err != nil {
				return selected, nil, err
			}
			continue
		}
		count++
		if count > 10000 || member.UncompressedSize64 > 1<<30-size {
			return selected, nil, errors.New("candidate payload exceeds extraction limits")
		}
		size += member.UncompressedSize64
		if member.Mode().Perm()&0111 != 0 {
			executables[name] = true
		}
		path := filepath.Join(stage, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return selected, nil, err
		}
		body, err := member.Open()
		if err != nil {
			return selected, nil, err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, member.Mode().Perm())
		if err != nil {
			body.Close()
			return selected, nil, err
		}
		written, copyErr := io.Copy(file, io.LimitReader(body, int64(member.UncompressedSize64)+1))
		closeErr := errors.Join(file.Close(), body.Close())
		if err := errors.Join(copyErr, closeErr); err != nil {
			return selected, nil, err
		}
		if uint64(written) != member.UncompressedSize64 {
			return selected, nil, fmt.Errorf("candidate payload member %s differs from ZIP size", name)
		}
		if err := os.Chmod(path, member.Mode().Perm()); err != nil {
			return selected, nil, err
		}
	}
	if count == 0 {
		return selected, nil, errors.New("candidate has no declarative payload files")
	}
	if err := os.Rename(stage, output); err != nil {
		return selected, nil, err
	}
	return selected, executables, nil
}
