package archive

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

const maxMetadataBytes = 8 << 20

func canonicalPackage(raw []byte) ([]byte, error) {
	pkg, err := manifest.ParsePackage(raw)
	if err != nil {
		return nil, err
	}
	return manifest.CanonicalPackage(pkg)
}

func ReadEntry(reader *zip.Reader, name string) ([]byte, error) {
	for _, file := range reader.File {
		if file.Name != name {
			continue
		}
		if !file.Mode().IsRegular() || file.UncompressedSize64 > maxMetadataBytes {
			return nil, fmt.Errorf("invalid metadata entry %q", name)
		}
		source, err := file.Open()
		if err != nil {
			return nil, err
		}
		defer source.Close()
		data, err := io.ReadAll(io.LimitReader(source, maxMetadataBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxMetadataBytes {
			return nil, fmt.Errorf("metadata entry %q exceeds size limit", name)
		}
		return data, nil
	}
	return nil, fmt.Errorf("missing archive entry %q", name)
}

func ReadPackage(reader *zip.Reader, manifestPath string) (manifest.PackageManifest, []byte, error) {
	if err := ValidateEntries(reader); err != nil {
		return manifest.PackageManifest{}, nil, err
	}
	raw, err := ReadEntry(reader, manifestPath)
	if err != nil {
		return manifest.PackageManifest{}, nil, err
	}
	pkg, err := manifest.ParsePackage(raw)
	if err != nil {
		return pkg, nil, err
	}
	canonical, err := manifest.CanonicalPackage(pkg)
	if err != nil {
		return pkg, nil, err
	}
	if !bytes.Equal(raw, canonical) {
		return pkg, nil, fmt.Errorf("embedded %s is not canonical TOML", manifestPath)
	}
	return pkg, raw, ValidatePackage(reader, pkg)
}

func ValidatePackage(reader *zip.Reader, pkg manifest.PackageManifest) error {
	paths := make(map[string]bool, len(reader.File))
	for _, file := range reader.File {
		paths[file.Name] = true
		for i, value := range file.Name {
			if value == '/' {
				paths[file.Name[:i+1]] = true
			}
		}
	}
	for _, mapping := range pkg.ManagedPaths {
		name := mapping.Source
		if mapping.Strategy == "directory" {
			name += "/"
		}
		if !paths[name] {
			return fmt.Errorf("missing managed source %q", name)
		}
		for _, excluded := range mapping.Exclude {
			if !strings.HasPrefix(excluded, mapping.Source+"/") || !(paths[excluded] || paths[excluded+"/"]) {
				return fmt.Errorf("invalid exclusion %q in source %q", excluded, mapping.Source)
			}
		}
	}
	var inputs config.DependencyConfig
	var err error
	if pkg.Config.Schema != "" {
		inputs.Schema, err = ReadEntry(reader, pkg.Config.Schema)
		if err != nil {
			return err
		}
	}
	if pkg.Config.Defaults != "" {
		inputs.Defaults, err = ReadEntry(reader, pkg.Config.Defaults)
		if err != nil {
			return err
		}
	}
	return config.ValidateArtifacts(pkg, inputs)
}
