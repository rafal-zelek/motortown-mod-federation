package release

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/canonical"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

func signingKeyFile(filename string) (string, error) {
	envFile := os.Getenv("MTMOD_SIGNING_KEY_FILE")
	if os.Getenv("MTMOD_SIGNING_KEY_PEM") != "" && (filename != "" || envFile != "") {
		return "", errors.New("MTMOD_SIGNING_KEY_PEM cannot be combined with --key-file or MTMOD_SIGNING_KEY_FILE")
	}
	return fallback(filename, envFile), nil
}

func readKey(filename string) ([]byte, error) {
	filename, err := signingKeyFile(filename)
	if err != nil {
		return nil, err
	}
	if filename == "" {
		return []byte(os.Getenv("MTMOD_SIGNING_KEY_PEM")), nil
	}
	key, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("signing key file is empty")
	}
	return key, nil
}

func signer(spec CreatorRelease, key []byte) (*manifest.ReleaseSignature, error) {
	pub, err := signing.PublicKey(key)
	if err != nil {
		return nil, err
	}
	id := signing.KeyID(pub)
	if spec.Signing.KeyID != "" && spec.Signing.KeyID != id {
		return nil, fmt.Errorf("signing key does not match configured key_id")
	}
	if spec.activeKeys != nil && !slices.Contains(spec.activeKeys, id) {
		return nil, fmt.Errorf("signing key %s is not a currently active key for %s in the trusted keyring", id, spec.Release.Repository)
	}
	revision := spec.Signing.PolicyRevision
	if revision == 0 {
		revision = 1
	}
	if spec.Signing.Algorithm != "" && spec.Signing.Algorithm != "ed25519" {
		return nil, fmt.Errorf("unsupported signing algorithm %q", spec.Signing.Algorithm)
	}
	return &manifest.ReleaseSignature{Algorithm: "ed25519", KeyID: id, PolicyRevision: revision}, nil
}

func sign(root *manifest.ReleaseRoot, spec CreatorRelease, key []byte) ([]byte, error) {
	var err error
	root.Signature, err = signer(spec, key)
	if err != nil {
		return nil, err
	}
	payload, err := manifest.CanonicalRelease(*root)
	if err != nil {
		return nil, err
	}
	return signing.SignCanonical(key, payload)
}

func Sign(directory string, spec CreatorRelease, keyFile string) error {
	root, _, err := readRoot(filepath.Join(directory, RootName))
	if err != nil {
		return err
	}
	if _, err := verifyAssets(root, directory); err != nil {
		return err
	}
	key, err := readKey(keyFile)
	if err != nil {
		return err
	}
	defer clear(key)
	if len(key) == 0 {
		return fmt.Errorf("release sign requires --key-file, MTMOD_SIGNING_KEY_FILE or MTMOD_SIGNING_KEY_PEM")
	}
	signature, err := sign(&root, spec, key)
	if err != nil {
		return err
	}
	return writeRelease(directory, root, signature)
}

func readRoot(filename string) (manifest.ReleaseRoot, []byte, error) {
	if err := regularFile(filename); err != nil {
		return manifest.ReleaseRoot{}, nil, err
	}
	payload, err := os.ReadFile(filename)
	if err != nil {
		return manifest.ReleaseRoot{}, nil, err
	}
	root, err := manifest.ParseRelease(payload)
	return root, payload, err
}

func Inspect(directory string) (manifest.ReleaseRoot, error) {
	root, _, err := readRoot(filepath.Join(directory, RootName))
	return root, err
}

type Registry struct {
	Schema   int                        `json:"schema"`
	Registry string                     `json:"registry"`
	Packages map[string]RegistryPackage `json:"packages"`
}

type RegistryPackage struct {
	Repository string            `json:"repository"`
	Releases   []RegistryRelease `json:"releases"`
}

type RegistryRelease struct {
	Version                        string             `json:"version"`
	Tag                            string             `json:"tag"`
	ReleaseManifestAsset           string             `json:"releaseManifestAsset"`
	ReleaseManifestSHA256          string             `json:"releaseManifestSha256"`
	ReleaseManifestSignature       string             `json:"releaseManifestSignature,omitempty"`
	ReleaseManifestSignatureSHA256 string             `json:"releaseManifestSignatureSha256,omitempty"`
	Artifacts                      []RegistryArtifact `json:"artifacts"`
}

type RegistryArtifact struct {
	Asset       string `json:"asset"`
	PackagePath string `json:"packagePath,omitempty"`
}

func registry(root manifest.ReleaseRoot, payload, signature []byte) ([]byte, error) {
	index := Registry{Schema: 1, Registry: "github-release", Packages: make(map[string]RegistryPackage)}
	for _, artifact := range root.Artifacts {
		entry := index.Packages[artifact.PackageID]
		entry.Repository = strings.TrimPrefix(root.Repository, "https://github.com/")
		record := RegistryRelease{Version: artifact.Version, Tag: root.Tag, ReleaseManifestAsset: RootName,
			ReleaseManifestSHA256: digest(payload), Artifacts: []RegistryArtifact{{Asset: artifact.Asset, PackagePath: artifact.PackagePath}}}
		if len(signature) > 0 {
			record.ReleaseManifestSignature = SignatureName
			record.ReleaseManifestSignatureSHA256 = digest(signature)
		}
		entry.Releases = append(entry.Releases, record)
		index.Packages[artifact.PackageID] = entry
	}
	return canonical.JSON(index)
}

func RegistryEntry(directory string) ([]byte, error) {
	root, payload, err := readRoot(filepath.Join(directory, RootName))
	if err != nil {
		return nil, err
	}
	var signature []byte
	if root.Signature != nil {
		signature, err = os.ReadFile(filepath.Join(directory, SignatureName))
		if err != nil {
			return nil, err
		}
	}
	return registry(root, payload, signature)
}

// BoundAssets lists the named artifacts and security evidence whose sizes and digests are bound by the root.
func BoundAssets(root manifest.ReleaseRoot) []manifest.ReleaseAsset {
	var assets []manifest.ReleaseAsset
	for _, artifact := range root.Artifacts {
		assets = append(assets, manifest.ReleaseAsset{Asset: artifact.Asset, SHA256: artifact.ArchiveSHA256, Size: artifact.ArchiveSize})
	}
	if root.Security != nil {
		for _, item := range []*manifest.ReleaseAsset{root.Security.SBOM, root.Security.Provenance} {
			if item != nil {
				assets = append(assets, *item)
			}
		}
		for _, scan := range root.Security.ScanAttestations {
			assets = append(assets, manifest.ReleaseAsset{Asset: scan.ReportAsset, SHA256: scan.ReportSHA256, Size: scan.ReportSize})
		}
	}
	return assets
}

func checksumBytes(root manifest.ReleaseRoot, payload, signature, entry []byte) []byte {
	assets := BoundAssets(root)
	assets = append(assets, manifest.ReleaseAsset{Asset: RootName, SHA256: digest(payload)}, manifest.ReleaseAsset{Asset: RegistryName, SHA256: digest(entry)})
	if len(signature) > 0 {
		assets = append(assets, manifest.ReleaseAsset{Asset: SignatureName, SHA256: digest(signature)})
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].Asset < assets[j].Asset })
	var sums strings.Builder
	for _, asset := range assets {
		fmt.Fprintf(&sums, "%s  %s\n", asset.SHA256, asset.Asset)
	}
	return []byte(sums.String())
}

func writeRelease(directory string, root manifest.ReleaseRoot, signature []byte) error {
	payload, err := manifest.CanonicalRelease(root)
	if err != nil {
		return err
	}
	if _, err := manifest.ParseRelease(payload); err != nil {
		return err
	}
	entry, err := registry(root, payload, signature)
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(directory, RootName), payload); err != nil {
		return err
	}
	if len(signature) > 0 {
		if err := writeFile(filepath.Join(directory, SignatureName), signature); err != nil {
			return err
		}
	} else if err := os.Remove(filepath.Join(directory, SignatureName)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := writeFile(filepath.Join(directory, RegistryName), entry); err != nil {
		return err
	}
	return writeFile(filepath.Join(directory, ChecksumsName), checksumBytes(root, payload, signature, entry))
}

func writeFile(filename string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(filename), ".mtmod-write-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	if err := os.Chmod(file.Name(), 0644); err != nil {
		return err
	}
	return os.Rename(file.Name(), filename)
}

func regularFile(filename string) error {
	info, err := os.Lstat(filename)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular release file: %s", filename)
	}
	return nil
}

func verifyAssets(root manifest.ReleaseRoot, directory string) ([]manifest.PackageManifest, error) {
	names := make(map[string]bool)
	for _, asset := range BoundAssets(root) {
		if err := validateAsset(asset.Asset); err != nil {
			return nil, err
		}
		key := strings.ToLower(asset.Asset)
		if names[key] {
			return nil, fmt.Errorf("duplicate release asset %s", asset.Asset)
		}
		names[key] = true
		filename := filepath.Join(directory, asset.Asset)
		if err := regularFile(filename); err != nil {
			return nil, err
		}
		info, err := archive.Digest(filename)
		if err != nil {
			return nil, err
		}
		if info.Size != asset.Size || info.SHA256 != asset.SHA256 {
			return nil, fmt.Errorf("asset %s differs from signed SHA-256 or size", asset.Asset)
		}
	}
	var packages []manifest.PackageManifest
	for _, artifact := range root.Artifacts {
		actual, pkg, _, err := examine(filepath.Join(directory, artifact.Asset), artifact.ManifestPath)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", artifact.Asset, err)
		}
		actual.PackagePath = artifact.PackagePath
		if !reflect.DeepEqual(actual, artifact) {
			return nil, fmt.Errorf("%s: embedded package metadata does not match release root", artifact.Asset)
		}
		packages = append(packages, pkg)
	}
	if err := validatePackages(packages); err != nil {
		return nil, err
	}
	if err := verifyFindings(root, directory); err != nil {
		return nil, err
	}
	return packages, nil
}

type Verified struct {
	Root     manifest.ReleaseRoot
	Packages []manifest.PackageManifest
}

func Verify(rootFilename string, keyring *signing.Keyring) (Verified, error) {
	var result Verified
	root, payload, err := readRoot(rootFilename)
	if err != nil {
		return result, err
	}
	if root.Signature == nil {
		return result, fmt.Errorf("release is unsigned")
	}
	canonicalPayload, err := manifest.CanonicalRelease(root)
	if err != nil {
		return result, err
	}
	if !bytes.Equal(payload, canonicalPayload) {
		return result, fmt.Errorf("release root is not canonical JSON")
	}
	directory := filepath.Dir(rootFilename)
	signaturePath := filepath.Join(directory, SignatureName)
	if err := regularFile(signaturePath); err != nil {
		return result, err
	}
	signature, err := os.ReadFile(signaturePath)
	if err != nil {
		return result, err
	}
	if err := keyring.Verify(root.Repository, root.Signature.KeyID, root.Signature.PolicyRevision, payload, signature); err != nil {
		return result, err
	}
	packages, err := verifyAssets(root, directory)
	if err != nil {
		return result, err
	}
	entry, err := registry(root, payload, signature)
	if err != nil {
		return result, err
	}
	for name, expected := range map[string][]byte{RegistryName: entry, ChecksumsName: checksumBytes(root, payload, signature, entry)} {
		filename := filepath.Join(directory, name)
		if err := regularFile(filename); err != nil {
			return result, err
		}
		actual, err := os.ReadFile(filename)
		if err != nil {
			return result, err
		}
		if !bytes.Equal(actual, expected) {
			return result, fmt.Errorf("%s differs from verified release", name)
		}
	}
	return Verified{root, packages}, nil
}

type PackageDiff struct {
	PackageID        string                             `json:"packageId"`
	PreviousVersion  string                             `json:"previousVersion,omitempty"`
	CandidateVersion string                             `json:"candidateVersion,omitempty"`
	ArchiveChanged   bool                               `json:"archiveChanged"`
	Compatibility    *compatibility.CompatibilityChange `json:"compatibility,omitempty"`
}

type ReleaseDiff struct {
	Old                 string        `json:"old"`
	New                 string        `json:"new"`
	Packages            []PackageDiff `json:"packages"`
	AttestationsChanged bool          `json:"attestationsChanged"`
}

func Diff(oldPath, newPath string, keyring *signing.Keyring) (ReleaseDiff, error) {
	old, err := Verify(oldPath, keyring)
	if err != nil {
		return ReleaseDiff{}, fmt.Errorf("old release: %w", err)
	}
	candidate, err := Verify(newPath, keyring)
	if err != nil {
		return ReleaseDiff{}, fmt.Errorf("new release: %w", err)
	}
	if !strings.EqualFold(old.Root.Repository, candidate.Root.Repository) {
		return ReleaseDiff{}, fmt.Errorf("release repositories differ")
	}
	result := ReleaseDiff{Old: old.Root.Release, New: candidate.Root.Release,
		AttestationsChanged: !reflect.DeepEqual(old.Root.Security, candidate.Root.Security)}
	previous := make(map[string][]int)
	for i, pkg := range old.Packages {
		previous[pkg.ID] = append(previous[pkg.ID], i)
	}
	matched := make(map[int]bool)
	for i, pkg := range candidate.Packages {
		artifact := candidate.Root.Artifacts[i]
		diff := PackageDiff{PackageID: pkg.ID, CandidateVersion: pkg.Version, ArchiveChanged: true}
		if indexes := previous[pkg.ID]; len(indexes) != 0 {
			index := indexes[0]
			for _, other := range indexes {
				if old.Packages[other].Version == pkg.Version {
					index = other
					break
				}
				currentVersion, _ := semver.StrictNewVersion(old.Packages[index].Version)
				otherVersion, _ := semver.StrictNewVersion(old.Packages[other].Version)
				if otherVersion.GreaterThan(currentVersion) {
					index = other
				}
			}
			oldPkg := old.Packages[index]
			diff.PreviousVersion = oldPkg.Version
			diff.ArchiveChanged = old.Root.Artifacts[index].ArchiveSHA256 != artifact.ArchiveSHA256
			change, err := compatibility.CompareContract(oldPkg, pkg)
			if err != nil {
				return ReleaseDiff{}, fmt.Errorf("package %s: %w", pkg.ID, err)
			}
			diff.Compatibility = &change
			matched[index] = true
		}
		result.Packages = append(result.Packages, diff)
	}
	for i, oldPkg := range old.Packages {
		if !matched[i] {
			result.Packages = append(result.Packages, PackageDiff{PackageID: oldPkg.ID, PreviousVersion: oldPkg.Version, ArchiveChanged: true})
		}
	}
	sort.SliceStable(result.Packages, func(i, j int) bool { return result.Packages[i].PackageID < result.Packages[j].PackageID })
	return result, nil
}
