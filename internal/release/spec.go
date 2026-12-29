package release

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

const (
	RootName      = "release-manifest.json"
	RegistryName  = "registry-entry.json"
	ChecksumsName = "SHA256SUMS"
	VTName        = "virustotal.attestation.json"
	// AttestationName is the Sigstore bundle of GitHub's artifact attestation. It
	// is made after the release and covers RootName, so neither RootName nor
	// ChecksumsName can list it.
	AttestationName = "release-manifest.sigstore.json"
)

type CreatorRelease struct {
	previousArchives map[string]string
	unchangedSince   *unchangedPackage
	productVersion   string
	recipeMaterials  map[string]string
	Schema           string `toml:"schema"`
	Release          struct {
		Version        string `toml:"version"`
		Tag            string `toml:"tag"`
		Commit         string `toml:"commit"`
		Repository     string `toml:"repository"`
		SourceSnapshot string `toml:"source_snapshot"`
	} `toml:"release"`
	Artifacts []ArtifactSpec `toml:"artifacts"`
	Previous  string         `toml:"previous"`
	Security  struct {
		SBOM             string     `toml:"sbom"`
		Provenance       string     `toml:"provenance"`
		ScanAttestations []ScanSpec `toml:"scan_attestations"`
	} `toml:"security"`
	Bundle struct {
		VT      string `toml:"vt"`
		Publish string `toml:"publish"`
	} `toml:"bundle"`
	Output struct {
		Directory       string `toml:"directory"`
		RegistryEntry   string `toml:"registry_entry"`
		ReleaseManifest string `toml:"release_manifest"`
		Checksums       string `toml:"checksums"`
	} `toml:"output"`
	base string
}

// unchangedPackage marks a product RC whose package must equal the stable one
// published in tag. The candidate version applies if it does not.
type unchangedPackage struct{ candidate, tag string }

func (u unchangedPackage) changed(pkg manifest.PackageManifest) error {
	return fmt.Errorf("candidate package %s predates published stable package %s in %s; bump [mod].version", u.candidate, pkg.Version, u.tag)
}

type ArtifactSpec struct {
	PackageManifest string   `toml:"package_manifest"`
	PackagePath     string   `toml:"package_path"`
	ManifestPath    string   `toml:"manifest_path"`
	Archive         string   `toml:"archive"`
	Asset           string   `toml:"asset"`
	SourceRoot      string   `toml:"source_root"`
	Previous        string   `toml:"previous"`
	Executables     []string `toml:"executables"`
}

type ScanSpec struct {
	Provider        string   `toml:"provider"`
	Mode            string   `toml:"mode"`
	Report          string   `toml:"report"`
	CoversArtifacts []string `toml:"covers_artifacts"`
}

func LoadSpec(filename string) (CreatorRelease, error) {
	var spec CreatorRelease
	full, err := filepath.Abs(filename)
	if err != nil {
		return spec, err
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return spec, err
	}
	decoder := toml.NewDecoder(bytes.NewReader(raw)).DisallowUnknownFields()
	if err := decoder.Decode(&spec); err != nil {
		return spec, err
	}
	spec.base = filepath.Dir(full)
	return spec, nil
}

func (spec CreatorRelease) resolve(filename string) string {
	if filename == "" || filepath.IsAbs(filename) {
		return filename
	}
	return filepath.Join(spec.base, filename)
}

func (spec CreatorRelease) OutputDirectory(inputDir, override string) string {
	if override != "" {
		return override
	}
	if spec.Output.Directory != "" {
		return spec.resolve(spec.Output.Directory)
	}
	if inputDir != "" {
		return filepath.Join(inputDir, "release")
	}
	return spec.resolve("dist/release")
}

var commitPattern = regexp.MustCompile(`^([[:xdigit:]]{40}|[[:xdigit:]]{64})$`)
var repositoryPattern = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+$`)

func (spec *CreatorRelease) validate(output string) error {
	encoded, err := toml.Marshal(spec)
	if err != nil {
		return err
	}
	if bytes.Contains(encoded, []byte("TODO_FILL_")) {
		return fmt.Errorf("creator spec contains unresolved TODO_FILL_ placeholder")
	}
	if spec.Schema != "motortown/release/v1" {
		return fmt.Errorf("invalid creator release schema %q", spec.Schema)
	}
	if len(spec.Artifacts) == 0 {
		return fmt.Errorf("creator release requires artifacts")
	}
	if !strings.HasPrefix(spec.Release.Repository, "https://") {
		spec.Release.Repository = "https://github.com/" + spec.Release.Repository
	}
	if !repositoryPattern.MatchString(spec.Release.Repository) || strings.HasSuffix(spec.Release.Repository, "/.") || strings.HasSuffix(spec.Release.Repository, "/..") {
		return fmt.Errorf("invalid GitHub repository %q", spec.Release.Repository)
	}
	if !commitPattern.MatchString(spec.Release.Commit) {
		return fmt.Errorf("release.commit must be a full Git commit hash")
	}
	if spec.Release.SourceSnapshot != "" {
		if spec.Release.SourceSnapshot != spec.Release.Commit {
			return fmt.Errorf("release.source_snapshot must equal the immutable release.commit")
		}
	} else {
		head, err := CheckoutCommit(spec.base)
		if err != nil {
			return fmt.Errorf("read checked-out HEAD: %w", err)
		}
		if head != spec.Release.Commit {
			return fmt.Errorf("release.commit %s differs from HEAD %s", spec.Release.Commit, head)
		}
	}
	if spec.Bundle.VT == "" {
		spec.Bundle.VT = "if-available"
	}
	if !slices.Contains([]string{"off", "lookup-only", "if-available", "required"}, spec.Bundle.VT) {
		return fmt.Errorf("invalid bundle.vt policy %q", spec.Bundle.VT)
	}
	if spec.Bundle.Publish != "" && spec.Bundle.Publish != "none" {
		return fmt.Errorf("invalid bundle.publish policy %q; publish assets in CI", spec.Bundle.Publish)
	}
	configuredOutput := spec.OutputDirectory("", "")
	outputFiles := map[string]string{
		RootName:      spec.Output.ReleaseManifest,
		RegistryName:  spec.Output.RegistryEntry,
		ChecksumsName: spec.Output.Checksums,
	}
	for name, filename := range outputFiles {
		if filename != "" && filepath.Clean(spec.resolve(filename)) != filepath.Join(configuredOutput, name) {
			return fmt.Errorf("configured %s path must use the standard filename in the output directory", name)
		}
	}
	for i := range spec.Artifacts {
		item := &spec.Artifacts[i]
		if item.Archive == "" && item.SourceRoot == "" {
			return fmt.Errorf("artifact requires archive or source_root")
		}
		if len(item.Executables) > 0 && item.SourceRoot == "" {
			return fmt.Errorf("artifact executables requires source_root")
		}
		if item.SourceRoot != "" {
			if item.PackageManifest == "" {
				return fmt.Errorf("artifact source_root requires package_manifest")
			}
			root := spec.resolve(item.SourceRoot)
			if inside, err := archive.Within(root, output); err != nil {
				return err
			} else if inside {
				return fmt.Errorf("release output must be outside source root %s", root)
			}
		}
		if item.Asset == "" && item.Archive != "" {
			item.Asset = filepath.Base(item.Archive)
		}
		if err := validateAsset(item.Asset); err != nil {
			return err
		}
		if !strings.HasSuffix(strings.ToLower(item.Asset), ".zip") || (item.Archive != "" && filepath.Base(item.Archive) != item.Asset) {
			return fmt.Errorf("asset %q must be a ZIP basename matching archive", item.Asset)
		}
		if item.ManifestPath == "" {
			item.ManifestPath = "mod.toml"
		}
		if err := archive.ValidatePath(item.ManifestPath); err != nil {
			return err
		}
	}
	return nil
}

func validateAsset(asset string) error {
	if err := archive.ValidatePath(asset); err != nil {
		return err
	}
	name := ownership.Fold(asset)
	if strings.Contains(asset, "/") || name == ownership.Fold(RootName) || name == ownership.Fold(RegistryName) || name == ownership.Fold(ChecksumsName) || name == ownership.Fold(AttestationName) {
		return fmt.Errorf("invalid release asset name %q", asset)
	}
	return nil
}
