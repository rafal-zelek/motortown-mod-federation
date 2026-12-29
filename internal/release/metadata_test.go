package release

import (
	"archive/zip"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

func readMetadata(t *testing.T, dir string, asset *manifest.ReleaseAsset, target any) {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join(dir, asset.Asset))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(payload)) != asset.SHA256 || int64(len(payload)) != asset.Size {
		t.Fatalf("incorrect root binding for %s", asset.Asset)
	}
	if err := json.Unmarshal(payload, target); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateMetadataFromReleaseArchives(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1700000000")
	spec, _ := releaseFixture(t)
	inputHash := fmt.Sprintf("%x", sha256.Sum256([]byte("observed input bytes")))
	materials := map[string]string{"file:legacy.zip": inputHash}
	build := func(t *testing.T) (manifest.ReleaseRoot, string) {
		t.Helper()
		stage := t.TempDir()
		if err := spec.validate(stage); err != nil {
			t.Fatal(err)
		}
		built, err := prepare(spec, stage, "")
		if err != nil {
			t.Fatal(err)
		}
		// Metadata lookup cannot assume recipe order matches sorted release order.
		slices.Reverse(built.packages)
		if err := generateMetadata(spec, stage, &built.root, built.packages, materials); err != nil {
			t.Fatal(err)
		}
		return built.root, stage
	}
	root, stage := build(t)
	repeat, _ := build(t)
	if !reflect.DeepEqual(root.Security, repeat.Security) {
		t.Fatal("regenerated metadata differs")
	}
	var doc spdxDocument
	readMetadata(t, stage, root.Security.SBOM, &doc)
	if doc.Version != "SPDX-2.3" || doc.Creation["created"] != "2023-11-14T22:13:20Z" ||
		len(doc.Packages) != 2 || len(doc.Files) != 4 {
		t.Fatalf("incorrect SPDX inventory: %+v", doc)
	}
	fileChecks := map[string][]spdxChecksum{}
	for _, file := range doc.Files {
		fileChecks[file.Name] = file.Checksums
	}
	for i, asset := range root.Artifacts {
		pkg := doc.Packages[i]
		if pkg.Filename != asset.Asset || pkg.Name != asset.PackageID || pkg.Checksums[0].Value != asset.ArchiveSHA256 {
			t.Fatalf("incorrect SPDX package: %+v", pkg)
		}
		reader, err := zip.OpenReader(filepath.Join(stage, asset.Asset))
		if err != nil {
			t.Fatal(err)
		}
		var sum1 []string
		for _, member := range reader.File {
			stream, err := member.Open()
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(stream)
			stream.Close()
			if err != nil {
				t.Fatal(err)
			}
			one := fmt.Sprintf("%x", sha1.Sum(raw))
			both := []spdxChecksum{{"SHA1", one}, {"SHA256", fmt.Sprintf("%x", sha256.Sum256(raw))}}
			name := "./" + asset.Asset + "!/" + member.Name
			if !reflect.DeepEqual(fileChecks[name], both) {
				t.Errorf("incorrect member inventory for %s", name)
			}
			sum1 = append(sum1, one)
		}
		reader.Close()
		slices.Sort(sum1)
		if code := fmt.Sprintf("%x", sha1.Sum([]byte(strings.Join(sum1, "")))); pkg.VerificationCode["packageVerificationCodeValue"] != code {
			t.Errorf("incorrect SPDX package verification code for %s", asset.Asset)
		}
	}
	dep := spdxRelationship{doc.Packages[0].ID, "DEPENDS_ON", doc.Packages[1].ID}
	if !slices.Contains(doc.Relationships, dep) {
		t.Fatalf("missing dependency %+v", dep)
	}
	var statement struct {
		Type          string `json:"_type"`
		PredicateType string `json:"predicateType"`
		Subject       []resourceDescriptor
		Predicate     struct {
			BuildDefinition struct{ ResolvedDependencies []resourceDescriptor }
		}
	}
	readMetadata(t, stage, root.Security.Provenance, &statement)
	if statement.Type != "https://in-toto.io/Statement/v1" || statement.PredicateType != "https://slsa.dev/provenance/v1" {
		t.Fatal("wrong attestation type")
	}
	subjects := make(map[string]string)
	for _, resource := range statement.Subject {
		subjects[resource.Name] = resource.Digest["sha256"]
	}
	expected := map[string]string{sbomAsset: root.Security.SBOM.SHA256}
	for _, asset := range root.Artifacts {
		expected[asset.Asset] = asset.ArchiveSHA256
	}
	if !reflect.DeepEqual(expected, subjects) {
		t.Fatalf("incorrect attestation subjects: %+v", subjects)
	}
	dependencies := []resourceDescriptor{
		{URI: "git+" + root.Repository, Digest: map[string]string{"gitCommit": root.Commit}},
		{URI: "file:legacy.zip", Digest: map[string]string{"sha256": inputHash}},
	}
	if !reflect.DeepEqual(statement.Predicate.BuildDefinition.ResolvedDependencies, dependencies) {
		t.Fatalf("incorrect source materials: %+v", statement.Predicate.BuildDefinition.ResolvedDependencies)
	}
}

func TestProvenanceRejectsPrivatePathsAndInvalidMaterialDigests(t *testing.T) {
	root := manifest.ReleaseRoot{Repository: "https://github.com/example/mod", Commit: strings.Repeat("a", 40)}
	sbom := &manifest.ReleaseAsset{Asset: sbomAsset}
	sum := sha256.Sum256([]byte("input"))
	hash := hex.EncodeToString(sum[:])
	for name, material := range map[string]map[string]string{
		"host path":          {"file:/private/staging/input.zip": hash},
		"escaping path":      {"file:../input.zip": hash},
		"raw path":           {"/tmp/build/previous.zip": hash},
		"unsupported digest": {"file:input.zip": "incorrect"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := packagingStatement(root, sbom, material); err == nil {
				t.Fatal("invalid source material accepted")
			}
		})
	}
}
