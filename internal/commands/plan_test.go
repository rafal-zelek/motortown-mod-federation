package commands

import (
	"archive/zip"
	"bytes"
	"io"
	"maps"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// testPackage is one package of publish.
type testPackage struct {
	id, version string
	needs       map[string]string
	paths       []manifest.ManagedPath
	files       map[string]string
}

// publish adds an attested release to the registry.
func publish(t *testing.T, registry *fixtureRegistry, version string, packages ...testPackage) {
	t.Helper()
	root := manifest.ReleaseRoot{Schema: 1, Release: version, Tag: "v" + version, Repository: fixtureRepo, Commit: strings.Repeat("a", 40)}
	base := 1000 * (len(registry.releases) + 1)
	files := []fixtureAsset{{base, "release-manifest.json"}, {base + 1, "release-manifest.sigstore.json"}}
	change(registry, func(r *fixtureRegistry) {
		for i, p := range packages {
			// Not CanonicalPackage: tests also publish invalid manifests.
			raw, err := toml.Marshal(manifest.PackageManifest{
				Schema: "motortown/package/v1", ID: p.id, Version: p.version, Engine: manifest.Engine{Game: "MotorTown"},
				Dependencies: p.needs, ManagedPaths: p.paths,
			})
			check(t, err)
			var archive bytes.Buffer
			writer := zip.NewWriter(&archive)
			content := map[string]string{"mod.toml": string(raw)}
			maps.Copy(content, p.files)
			for name, data := range content {
				entry, err := writer.Create(name)
				check(t, err)
				_, err = io.WriteString(entry, data)
				check(t, err)
			}
			check(t, writer.Close())
			asset := fixtureAsset{base + 2 + i, p.id + ".zip"}
			files = append(files, asset)
			r.assets[asset.ID] = archive.Bytes()
			root.Artifacts = append(root.Artifacts, manifest.ReleaseArtifact{
				PackageID: p.id, PackagePath: p.id, Asset: asset.Name, Version: p.version, ArchiveSHA256: hash(archive.Bytes()), ArchiveSize: int64(archive.Len()),
				ManifestPath: "mod.toml", PackageManifestSHA256: hash(raw), PackageManifestSize: int64(len(raw)),
			})
		}
		data, err := manifest.CanonicalRelease(root)
		check(t, err)
		r.assets[base], r.assets[base+1] = data, r.sigstore.AttestManifest(data)
		r.releases = append(r.releases, fixtureRelease{root.Tag, files})
	})
}

func published(id, version string) resolver.SourceSelector {
	return resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: id, Selector: version}
}

func TestPlanNamesDependenciesAndRepositories(t *testing.T) {
	svc, registry, project := newFixture(t)
	folder := func(id string) []manifest.ManagedPath {
		return []manifest.ManagedPath{{Source: "payload", Target: "mods/" + id, Strategy: "directory"}}
	}
	publish(t, registry, "3.0.0",
		testPackage{id: "publisher.car", version: "3.0.0", needs: map[string]string{"publisher.lib": "3.0.0"}, paths: folder("car"), files: map[string]string{"payload/a": "a"}},
		testPackage{id: "publisher.lib", version: "3.0.0", paths: folder("lib"), files: map[string]string{"payload/b": "b"}})
	check(t, svc.Add(t.Context(), project, published("publisher.car", "3.0.0"), Overrides{}))
	var out bytes.Buffer
	svc.Output = &out
	check(t, svc.Inspect(t.Context(), project, false, true, false))
	for _, line := range []string{
		"install publisher.car@3.0.0 from publisher/repository (publisher.car.zip)\n",
		"install publisher.lib@3.0.0 from publisher/repository (publisher.lib.zip), needed by publisher.car\n",
	} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("%q lacks %q", out.String(), line)
		}
	}
}
