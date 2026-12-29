package release

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

type BundleOptions struct {
	OutputDir string
	Previous  string
	KeyFile   string
	// Unsigned is the author's explicit request to bundle without signing.
	Unsigned bool
}

type BundleResult struct {
	ReleaseRootPath string
	SignaturePath   string
	RegistryPath    string
	ChecksumsPath   string
	VTStatus        string
	SignStatus      string
}

type prepared struct {
	root     manifest.ReleaseRoot
	packages []manifest.PackageManifest
}

func BuildRoot(spec CreatorRelease) (manifest.ReleaseRoot, error) {
	temp, err := os.MkdirTemp("", "mtmod-root-")
	if err != nil {
		return manifest.ReleaseRoot{}, err
	}
	defer os.RemoveAll(temp)
	if err := spec.validate(spec.OutputDirectory("", "")); err != nil {
		return manifest.ReleaseRoot{}, err
	}
	build, err := prepare(spec, temp, "")
	return build.root, err
}

func Build(spec CreatorRelease, options BundleOptions) (BundleResult, error) {
	return emit(context.Background(), "", spec, options)
}

func Bundle(ctx context.Context, inputDir string, spec CreatorRelease, options ...BundleOptions) (BundleResult, error) {
	var option BundleOptions
	if len(options) > 0 {
		option = options[0]
	}
	return emit(ctx, inputDir, spec, option)
}

func Validate(spec CreatorRelease, options BundleOptions) (manifest.ReleaseRoot, error) {
	output := spec.OutputDirectory("", options.OutputDir)
	if err := spec.validate(output); err != nil {
		return manifest.ReleaseRoot{}, err
	}
	temp, err := os.MkdirTemp("", "mtmod-validation-")
	if err != nil {
		return manifest.ReleaseRoot{}, err
	}
	defer os.RemoveAll(temp)
	built, err := prepare(spec, temp, options.Previous)
	return built.root, err
}

func emit(ctx context.Context, inputDir string, spec CreatorRelease, options BundleOptions) (BundleResult, error) {
	output, err := filepath.Abs(spec.OutputDirectory(inputDir, options.OutputDir))
	if err != nil {
		return BundleResult{}, err
	}
	if err := spec.validate(output); err != nil {
		return BundleResult{}, err
	}
	if err := requireClean(output); err != nil {
		return BundleResult{}, err
	}
	if err := spec.separateSigningKey(options.KeyFile); err != nil {
		return BundleResult{}, err
	}
	if inputDir != "" {
		if err := validateInput(spec, inputDir, output); err != nil {
			return BundleResult{}, err
		}
	}
	var privateKey []byte
	result := BundleResult{VTStatus: "skipped_by_policy", SignStatus: "skipped_by_policy"}
	switch {
	case inputDir == "" || spec.Bundle.Sign == "off":
	case options.Unsigned:
		if spec.Bundle.Sign == "required" {
			return result, fmt.Errorf("bundle.sign = \"required\" does not allow --unsigned")
		}
		if options.KeyFile != "" {
			return result, fmt.Errorf("--unsigned cannot be combined with --key-file")
		}
		result.SignStatus = "skipped_by_flag"
	default:
		privateKey, err = readKey(options.KeyFile)
		if err != nil {
			return result, err
		}
		defer clear(privateKey)
		if len(privateKey) == 0 {
			hint := ", or pass --unsigned for a bundle that is not signed"
			if spec.Bundle.Sign == "required" {
				hint = ""
			}
			return result, fmt.Errorf("bundle signing requires a key: set MTMOD_SIGNING_KEY_FILE (or --key-file) or MTMOD_SIGNING_KEY_PEM%s", hint)
		} else if _, err := signer(spec, privateKey); err != nil {
			return result, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return result, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(output), ".mtmod-release-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(stage)
	built, err := prepare(spec, stage, options.Previous)
	if err != nil {
		return result, err
	}
	if inputDir != "" {
		result.VTStatus, err = scanBundle(ctx, &built.root, stage, spec.Bundle.VT)
		if err != nil {
			return result, err
		}
	}
	var signature []byte
	if len(privateKey) > 0 {
		signature, err = sign(&built.root, spec, privateKey)
		if err != nil {
			return result, err
		}
		result.SignStatus = "signed"
	}
	if err := writeRelease(stage, built.root, signature); err != nil {
		return result, err
	}
	if err := requireClean(output); err != nil {
		return result, err
	}
	if err := os.Rename(stage, output); err != nil {
		// Directory rename over an existing empty directory is unavailable on some platforms.
		if removeErr := os.Remove(output); removeErr != nil {
			return result, err
		}
		if err := os.Rename(stage, output); err != nil {
			return result, err
		}
	}
	result.ReleaseRootPath = filepath.Join(output, RootName)
	result.RegistryPath = filepath.Join(output, RegistryName)
	result.ChecksumsPath = filepath.Join(output, ChecksumsName)
	if len(signature) > 0 {
		result.SignaturePath = filepath.Join(output, SignatureName)
	}
	return result, nil
}

func requireClean(directory string) error {
	info, err := os.Lstat(directory)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("release output must be a directory: %s", directory)
	}
	items, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	if len(items) != 0 {
		return fmt.Errorf("release output must be clean: %s", directory)
	}
	return nil
}

func validateInput(spec CreatorRelease, input, output string) error {
	base, err := filepath.Abs(input)
	if err != nil {
		return err
	}
	info, err := os.Lstat(base)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("bundle input must be a directory")
	}
	if inside, err := archive.Within(base, output); err != nil {
		return err
	} else if inside && base == output {
		return fmt.Errorf("release output must differ from bundle input")
	}
	files := make(map[string]bool)
	roots := make(map[string]bool)
	add := func(filename string, directory bool, required bool) error {
		if filename == "" {
			return nil
		}
		name, err := filepath.Abs(spec.resolve(filename))
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(base, name)
		if err != nil {
			return err
		}
		if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			if required {
				return fmt.Errorf("declared artifact outside bundle input: %s", name)
			}
			return nil
		}
		if directory {
			if relative == "." {
				return fmt.Errorf("source_root must be a separate child of bundle input")
			}
			roots[name] = true
		} else {
			files[name] = true
		}
		return nil
	}
	for _, artifact := range spec.Artifacts {
		if err := add(artifact.PackageManifest, false, false); err != nil {
			return err
		}
		if artifact.SourceRoot != "" {
			if err := add(artifact.SourceRoot, true, true); err != nil {
				return err
			}
		} else if err := add(artifact.Archive, false, true); err != nil {
			return err
		}
	}
	for _, filename := range []string{spec.Security.SBOM, spec.Security.Provenance} {
		if err := add(filename, false, true); err != nil {
			return err
		}
	}
	for _, scan := range spec.Security.ScanAttestations {
		if err := add(scan.Report, false, true); err != nil {
			return err
		}
	}
	return filepath.WalkDir(base, func(filename string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if filename == base {
			return nil
		}
		if item.IsDir() {
			if filename == output || roots[filename] {
				return filepath.SkipDir
			}
			return nil
		}
		if !item.Type().IsRegular() {
			return fmt.Errorf("non-regular bundle input %s", filename)
		}
		if !files[filename] {
			return fmt.Errorf("undeclared bundle input %s", filename)
		}
		return nil
	})
}

func prepare(spec CreatorRelease, directory, previousOverride string) (prepared, error) {
	built := prepared{root: manifest.ReleaseRoot{
		Schema: 1, Release: fallback(spec.productVersion, spec.Release.Version), Repository: spec.Release.Repository, Tag: spec.Release.Tag, Commit: spec.Release.Commit,
	}}
	names := make(map[string]bool)
	reserve := func(name string) error {
		if err := validateAsset(name); err != nil {
			return err
		}
		folded := ownership.Fold(name)
		if names[folded] {
			return fmt.Errorf("duplicate release asset %q", name)
		}
		names[folded] = true
		return nil
	}
	epoch, err := archive.Epoch()
	if err != nil {
		return built, err
	}
	var overrideMatched bool
	for _, item := range spec.Artifacts {
		if err := reserve(item.Asset); err != nil {
			return built, err
		}
		path := filepath.Join(directory, item.Asset)
		if item.SourceRoot != "" {
			_, err = archive.Build(archive.PackSpec{
				Root: spec.resolve(item.SourceRoot), ManifestFile: spec.resolve(item.PackageManifest),
				ManifestPath: item.ManifestPath, Output: path, Epoch: epoch, Executables: item.Executables,
			})
		} else {
			err = copyAsset(spec.resolve(item.Archive), path)
		}
		if err != nil {
			return built, err
		}
		artifact, pkg, embedded, err := examine(path, item.ManifestPath)
		if err != nil {
			return built, fmt.Errorf("asset %s: %w", item.Asset, err)
		}
		artifact.PackagePath = item.PackagePath
		if item.PackageManifest != "" {
			source, err := readPackage(spec.resolve(item.PackageManifest))
			if err != nil {
				return built, err
			}
			canonical, err := manifest.CanonicalPackage(source)
			if err != nil {
				return built, err
			}
			if !bytes.Equal(embedded, canonical) {
				return built, fmt.Errorf("embedded %s differs from %s", item.ManifestPath, item.PackageManifest)
			}
		}
		if err := validateCompatibility(pkg); err != nil {
			return built, err
		}
		if bytes.Contains(embedded, []byte("TODO_FILL_")) {
			return built, fmt.Errorf("package %s contains unresolved TODO_FILL_ placeholder", pkg.ID)
		}
		previous := spec.resolve(item.Previous)
		sharedPrevious := previous == ""
		if sharedPrevious {
			previous = spec.resolve(spec.Previous)
		}
		if previousOverride != "" {
			previous, sharedPrevious = previousOverride, true
		}
		if previous != "" {
			old, err := readPackage(previous)
			if err != nil {
				return built, err
			}
			if old.ID == pkg.ID {
				if _, err := compatibility.CompareContract(old, pkg); err != nil {
					if spec.unchangedSince != nil {
						return built, spec.unchangedSince.changed(pkg)
					}
					return built, fmt.Errorf("package %s: %w", pkg.ID, err)
				}
				if old.Version == pkg.Version && spec.previousArchives[item.PackagePath] != "" {
					same, err := equivalentPackageArchives(path, spec.previousArchives[item.PackagePath])
					if err != nil {
						return built, err
					}
					if !same && spec.unchangedSince != nil {
						return built, spec.unchangedSince.changed(pkg)
					}
					if !same {
						return built, fmt.Errorf("package %s version %s differs from the signed previous package; bump [mod].version", pkg.ID, pkg.Version)
					}
					// Reuse the signed archive so repeated product releases preserve the
					// exact package bytes, including ZIP metadata.
					if err := os.Remove(path); err != nil {
						return built, err
					}
					if err := copyAsset(spec.previousArchives[item.PackagePath], path); err != nil {
						return built, err
					}
					artifact, _, _, err = examine(path, item.ManifestPath)
					if err != nil {
						return built, err
					}
					artifact.PackagePath = item.PackagePath
				}
				overrideMatched = true
			} else if !sharedPrevious {
				return built, fmt.Errorf("previous package %s does not match %s", old.ID, pkg.ID)
			}
		}
		built.root.Artifacts = append(built.root.Artifacts, artifact)
		built.packages = append(built.packages, pkg)
	}
	if (previousOverride != "" || spec.Previous != "") && !overrideMatched {
		return built, fmt.Errorf("previous package manifest does not match any release artifact")
	}
	if err := validatePackages(built.packages); err != nil {
		return built, err
	}
	sort.Slice(built.root.Artifacts, func(i, j int) bool {
		return built.root.Artifacts[i].Asset < built.root.Artifacts[j].Asset
	})
	if err := staticSecurity(&built.root, spec, directory, reserve); err != nil {
		return built, err
	}
	if spec.recipeMaterials != nil {
		for _, name := range []string{sbomAsset, provenanceAsset} {
			if err := reserve(name); err != nil {
				return built, err
			}
		}
		if err := generateMetadata(spec, directory, &built.root, built.packages, spec.recipeMaterials); err != nil {
			return built, err
		}
	}
	data, err := manifest.CanonicalRelease(built.root)
	if err != nil {
		return built, err
	}
	_, err = manifest.ParseRelease(data)
	return built, err
}

func copyAsset(source, destination string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("release asset is not a regular file: %s", source)
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, input)
	return errors.Join(err, file.Close())
}

func readPackage(filename string) (manifest.PackageManifest, error) {
	raw, err := os.ReadFile(filename)
	if err != nil {
		return manifest.PackageManifest{}, err
	}
	pkg, err := manifest.ParsePackage(raw)
	if err != nil {
		return pkg, fmt.Errorf("parse %s: %w", filename, err)
	}
	return pkg, nil
}

func examine(filename, manifestPath string) (manifest.ReleaseArtifact, manifest.PackageManifest, []byte, error) {
	var artifact manifest.ReleaseArtifact
	var pkg manifest.PackageManifest
	info, err := archive.Digest(filename)
	if err != nil {
		return artifact, pkg, nil, err
	}
	reader, err := zip.OpenReader(filename)
	if err != nil {
		return artifact, pkg, nil, err
	}
	defer reader.Close()
	pkg, raw, err := archive.ReadPackage(&reader.Reader, manifestPath)
	if err != nil {
		return artifact, pkg, nil, err
	}
	artifact = manifest.ReleaseArtifact{
		PackageID: pkg.ID, Version: pkg.Version, Asset: filepath.Base(filename), ArchiveSHA256: info.SHA256,
		ArchiveSize: info.Size, ManifestPath: manifestPath, PackageManifestSHA256: digest(raw),
		PackageManifestSize: int64(len(raw)),
	}
	if pkg.Config.Schema != "" {
		schema, err := archive.ReadEntry(&reader.Reader, pkg.Config.Schema)
		if err != nil {
			return artifact, pkg, nil, err
		}
		artifact.ConfigSchema = &manifest.ReleaseAsset{Asset: pkg.Config.Schema, SHA256: digest(schema), Size: int64(len(schema))}
	}
	return artifact, pkg, raw, nil
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
