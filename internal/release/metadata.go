package release

import (
	"archive/zip"
	"crypto/sha1" // SPDX 2.3 requires SHA-1 for its package verification code.
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

const (
	sbomAsset       = "sbom.spdx.json"
	provenanceAsset = "provenance.json"
	noAssertion     = "NOASSERTION"
)

type spdxChecksum struct {
	Algorithm string `json:"algorithm"`
	Value     string `json:"checksumValue"`
}

type spdxRelationship struct {
	From string `json:"spdxElementId"`
	Type string `json:"relationshipType"`
	To   string `json:"relatedSpdxElement"`
}

type spdxFile struct {
	ID               string         `json:"SPDXID"`
	Name             string         `json:"fileName"`
	Checksums        []spdxChecksum `json:"checksums"`
	LicenseConcluded string         `json:"licenseConcluded"`
	LicenseInfo      []string       `json:"licenseInfoInFiles"`
	Copyright        string         `json:"copyrightText"`
}

type spdxPackage struct {
	ID               string            `json:"SPDXID"`
	Name             string            `json:"name"`
	Version          string            `json:"versionInfo"`
	Filename         string            `json:"packageFileName"`
	DownloadLocation string            `json:"downloadLocation"`
	Analyzed         bool              `json:"filesAnalyzed"`
	VerificationCode map[string]string `json:"packageVerificationCode"`
	Checksums        []spdxChecksum    `json:"checksums"`
	LicenseDeclared  string            `json:"licenseDeclared"`
	LicenseConcluded string            `json:"licenseConcluded"`
	LicenseInfo      []string          `json:"licenseInfoFromFiles"`
	Copyright        string            `json:"copyrightText"`
}

type spdxDocument struct {
	Version       string             `json:"spdxVersion"`
	DataLicense   string             `json:"dataLicense"`
	ID            string             `json:"SPDXID"`
	Name          string             `json:"name"`
	Namespace     string             `json:"documentNamespace"`
	Creation      map[string]any     `json:"creationInfo"`
	Packages      []spdxPackage      `json:"packages"`
	Files         []spdxFile         `json:"files"`
	Relationships []spdxRelationship `json:"relationships"`
}

type resourceDescriptor struct {
	Name   string            `json:"name,omitempty"`
	URI    string            `json:"uri,omitempty"`
	Digest map[string]string `json:"digest"`
}

// generateMetadata inventories the finalized package ZIPs. materials contains only
// the public names and SHA-256 digests of inputs actually read by the recipe.
func generateMetadata(_ CreatorRelease, directory string, root *manifest.ReleaseRoot, packages []manifest.PackageManifest, materials map[string]string) error {
	if root.Security != nil && (root.Security.SBOM != nil || root.Security.Provenance != nil) {
		return errors.New("release already declares an SBOM or provenance")
	}
	doc, err := inventory(directory, *root, packages)
	if err != nil {
		return err
	}
	sbom, err := saveMetadata(directory, sbomAsset, doc)
	if err != nil {
		return err
	}
	statement, err := packagingStatement(*root, sbom, materials)
	if err != nil {
		return err
	}
	provenance, err := saveMetadata(directory, provenanceAsset, statement)
	if err != nil {
		return err
	}
	if root.Security == nil {
		root.Security = new(manifest.ReleaseSecurity)
	}
	root.Security.SBOM, root.Security.Provenance = sbom, provenance
	return nil
}

func saveMetadata(dir, name string, value any) (*manifest.ReleaseAsset, error) {
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	dataHash := sha256.New()
	err = json.NewEncoder(io.MultiWriter(file, dataHash)).Encode(value)
	stat, statErr := file.Stat()
	if err := errors.Join(err, statErr, file.Close()); err != nil {
		return nil, err
	}
	return &manifest.ReleaseAsset{Asset: name, SHA256: hex.EncodeToString(dataHash.Sum(nil)), Size: stat.Size()}, nil
}

func inventory(directory string, root manifest.ReleaseRoot, packages []manifest.PackageManifest) (spdxDocument, error) {
	epoch, err := archive.Epoch()
	if err != nil {
		return spdxDocument{}, err
	}
	if epoch.IsZero() {
		epoch = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC) // default normalized ZIP epoch
	}
	doc := spdxDocument{
		Version: "SPDX-2.3", DataLicense: "CC0-1.0", ID: "SPDXRef-DOCUMENT", Name: root.Tag,
		Creation: map[string]any{"created": epoch.Format(time.RFC3339), "creators": []string{"Tool: mtmod"}},
	}
	type coordinate struct{ id, version string }
	manifests := make(map[coordinate]manifest.PackageManifest, len(packages))
	ids := make(map[coordinate]string, len(packages))
	for _, pkg := range packages {
		manifests[coordinate{pkg.ID, pkg.Version}] = pkg
	}
	// Release roots are ordered by asset. Numeric SPDX IDs avoid collisions for
	// identifiers with characters that SPDX doesn't permit in an element ID.
	for i, artifact := range root.Artifacts {
		key := coordinate{artifact.PackageID, artifact.Version}
		pkg, ok := manifests[key]
		if !ok {
			return spdxDocument{}, fmt.Errorf("missing inventoried manifest for %s", artifact.Asset)
		}
		pkgID := fmt.Sprintf("SPDXRef-Package-%d", i+1)
		ids[key] = pkgID
		files, verification, err := inventoryFiles(filepath.Join(directory, artifact.Asset), i+1)
		if err != nil {
			return spdxDocument{}, fmt.Errorf("inventory %s: %w", artifact.Asset, err)
		}
		license := pkg.License
		if license == "" {
			license = noAssertion
		}
		doc.Packages = append(doc.Packages, spdxPackage{
			ID: pkgID, Name: pkg.ID, Version: pkg.Version, Filename: artifact.Asset,
			DownloadLocation: noAssertion, Analyzed: true,
			VerificationCode: map[string]string{"packageVerificationCodeValue": verification},
			Checksums:        []spdxChecksum{{"SHA256", artifact.ArchiveSHA256}},
			LicenseDeclared:  license, LicenseConcluded: noAssertion, LicenseInfo: []string{noAssertion}, Copyright: noAssertion,
		})
		doc.Files = append(doc.Files, files...)
		doc.Relationships = append(doc.Relationships, spdxRelationship{doc.ID, "DESCRIBES", pkgID})
		for _, file := range files {
			doc.Relationships = append(doc.Relationships, spdxRelationship{pkgID, "CONTAINS", file.ID})
		}
	}
	for _, artifact := range root.Artifacts {
		key := coordinate{artifact.PackageID, artifact.Version}
		pkg := manifests[key]
		for _, dep := range slices.Sorted(maps.Keys(pkg.Dependencies)) {
			to := ids[coordinate{dep, pkg.Dependencies[dep]}]
			if to != "" && pkg.DependencySources[dep] == "" {
				doc.Relationships = append(doc.Relationships, spdxRelationship{ids[key], "DEPENDS_ON", to})
			}
		}
	}
	identity := sha256.New()
	if err := json.NewEncoder(identity).Encode(doc); err != nil {
		return spdxDocument{}, err
	}
	doc.Namespace = fmt.Sprintf("%s/spdx/%s/%x", root.Repository, root.Commit, identity.Sum(nil))
	return doc, nil
}

func inventoryFiles(path string, packageNumber int) ([]spdxFile, string, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, "", err
	}
	defer reader.Close()
	// Match the installer's maximum entries and expanded bytes per archive.
	const maxExpanded = 4 << 30
	if len(reader.File) > 100_000 {
		return nil, "", fmt.Errorf("too many archive entries")
	}
	slices.SortFunc(reader.File, func(a, b *zip.File) int { return strings.Compare(a.Name, b.Name) })
	var files []spdxFile
	var fileHashes []string
	var expanded uint64
	for _, entry := range reader.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if entry.UncompressedSize64 > maxExpanded-expanded {
			return nil, "", fmt.Errorf("expanded archive exceeds size limit")
		}
		expanded += entry.UncompressedSize64
		hash1, hash256 := sha1.New(), sha256.New()
		src, err := entry.Open()
		if err != nil {
			return nil, "", err
		}
		n, readErr := io.Copy(io.MultiWriter(hash1, hash256), io.LimitReader(src, int64(entry.UncompressedSize64)+1))
		if err := errors.Join(readErr, src.Close()); err != nil {
			return nil, "", err
		}
		if uint64(n) != entry.UncompressedSize64 {
			return nil, "", fmt.Errorf("incorrect expanded size of %s", entry.Name)
		}
		sha1Hex := hex.EncodeToString(hash1.Sum(nil))
		fileHashes = append(fileHashes, sha1Hex)
		files = append(files, spdxFile{
			ID:               fmt.Sprintf("SPDXRef-File-%d-%d", packageNumber, len(files)+1),
			Name:             "./" + filepath.Base(path) + "!/" + entry.Name,
			Checksums:        []spdxChecksum{{"SHA1", sha1Hex}, {"SHA256", hex.EncodeToString(hash256.Sum(nil))}},
			LicenseConcluded: noAssertion, LicenseInfo: []string{noAssertion}, Copyright: noAssertion,
		})
	}
	slices.Sort(fileHashes)
	pkgHash := sha1.New()
	for _, hash := range fileHashes {
		io.WriteString(pkgHash, hash)
	}
	return files, hex.EncodeToString(pkgHash.Sum(nil)), nil
}

func packagingStatement(root manifest.ReleaseRoot, sbom *manifest.ReleaseAsset, materials map[string]string) (map[string]any, error) {
	var subjects []resourceDescriptor
	for _, artifact := range root.Artifacts {
		subjects = append(subjects, resourceDescriptor{Name: artifact.Asset, Digest: map[string]string{"sha256": artifact.ArchiveSHA256}})
	}
	subjects = append(subjects, resourceDescriptor{Name: sbom.Asset, Digest: map[string]string{"sha256": sbom.SHA256}})
	deps := []resourceDescriptor{{URI: "git+" + root.Repository, Digest: map[string]string{"gitCommit": root.Commit}}}
	for _, uri := range slices.Sorted(maps.Keys(materials)) {
		name, found := strings.CutPrefix(uri, "file:")
		if !found || archive.ValidatePath(name) != nil {
			return nil, fmt.Errorf("material URI must be a relative file reference")
		}
		hash, err := hex.DecodeString(materials[uri])
		if err != nil || len(hash) != sha256.Size {
			return nil, fmt.Errorf("invalid SHA-256 of %s", name)
		}
		deps = append(deps, resourceDescriptor{URI: uri, Digest: map[string]string{"sha256": materials[uri]}})
	}
	builder := map[string]any{"id": "urn:motortown:mtmod:local-packaging"}
	if info, ok := debug.ReadBuildInfo(); ok {
		var revision string
		var dirty bool
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				revision = setting.Value
			case "vcs.modified":
				dirty = setting.Value == "true"
			}
		}
		if !dirty && commitPattern.MatchString(revision) {
			builder["version"] = map[string]string{"mtmodRevision": revision}
		}
	}
	return map[string]any{
		"_type": "https://in-toto.io/Statement/v1", "subject": subjects, "predicateType": "https://slsa.dev/provenance/v1",
		"predicate": map[string]any{
			"buildDefinition": map[string]any{
				"buildType":            "urn:motortown:mtmod:bundle:v1",
				"externalParameters":   map[string]string{"repository": root.Repository, "tag": root.Tag, "version": root.Release},
				"resolvedDependencies": deps,
			},
			"runDetails": map[string]any{"builder": builder},
		},
	}, nil
}
