package install

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

func temp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func fixture(t *testing.T, id string, mappings []manifest.ManagedPath, files map[string]string) VerifiedArchive {
	t.Helper()
	pkg := manifest.PackageManifest{Schema: "motortown/package/v1", ID: id, Version: "1.0.0", Engine: manifest.Engine{Game: "MotorTown"}, ManagedPaths: mappings}
	path, artifact := writeArchive(t, pkg, files)
	verified, err := VerifyArchive(path, artifact)
	if err != nil {
		t.Fatal(err)
	}
	return verified
}

func writeArchive(t *testing.T, pkg manifest.PackageManifest, files map[string]string) (string, manifest.ReleaseArtifact) {
	t.Helper()
	raw, err := manifest.CanonicalPackage(pkg)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(temp(t), "package.zip")
	output, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(output)
	add := func(path, value string) {
		entry, err := writer.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
	}
	add("mod.toml", string(raw))
	for path, value := range files {
		add(path, value)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	artifact := manifest.ReleaseArtifact{PackageID: pkg.ID, Version: pkg.Version, ManifestPath: "mod.toml", PackageManifestSHA256: ownership.Hash(raw), PackageManifestSize: int64(len(raw)), ArchiveSHA256: ownership.Hash(data), ArchiveSize: int64(len(data))}
	return name, artifact
}

func TestVerifyArchiveSafety(t *testing.T) {
	pkg := manifest.PackageManifest{Schema: "motortown/package/v1", ID: "test.mod", Version: "1.0.0", Engine: manifest.Engine{Game: "MotorTown"}}
	for name, entries := range map[string]map[string]string{
		"traversal":          {"../outside": "x"},
		"absolute":           {"/outside": "x"},
		"case collision":     {"a/X": "x", "A/y": "y"},
		"duplicate manifest": {"mod.toml": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			path, artifact := writeArchive(t, pkg, entries)
			if _, err := VerifyArchive(path, artifact); err == nil {
				t.Fatal("unsafe archive accepted")
			}
		})
	}
	t.Run("embedded manifest hash", func(t *testing.T) {
		path, artifact := writeArchive(t, pkg, nil)
		artifact.PackageManifestSHA256 = strings.Repeat("0", 64)
		if _, err := VerifyArchive(path, artifact); err == nil {
			t.Fatal("wrong manifest hash accepted")
		}
	})
}
