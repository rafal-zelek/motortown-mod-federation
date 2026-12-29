package commands

import (
	"bytes"
	"crypto/ed25519"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// carry publishes the 1.0.0 package bytes again in another product release.
func carry(t *testing.T, registry *fixtureRegistry, product string) {
	t.Helper()
	registry.mu.Lock()
	defer registry.mu.Unlock()
	root, err := manifest.ParseRelease(registry.assets[1])
	if err != nil {
		t.Fatal(err)
	}
	root.Release, root.Tag = product, "v"+product
	data, err := manifest.CanonicalRelease(root)
	if err != nil {
		t.Fatal(err)
	}
	base := 100 * (len(registry.releases) + 1)
	registry.assets[base] = data
	registry.assets[base+1] = ed25519.Sign(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)), data)
	registry.assets[base+2] = registry.assets[3]
	registry.releases = append(registry.releases, fixtureRelease{root.Tag, []fixtureAsset{
		{base, "release-manifest.json"}, {base + 1, "release-manifest.sig"}, {base + 2, "demo.zip"},
	}})
}

func TestLockSurvivesLaterReleaseOfSameBytes(t *testing.T) {
	for _, first := range []string{"9.0.0", "10.0.0-rc.1"} {
		t.Run(first, func(t *testing.T) {
			svc, registry, project := newFixture(t)
			registry.releases = nil
			carry(t, registry, first)
			source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}
			if err := svc.Add(t.Context(), project, source, Overrides{}); err != nil {
				t.Fatal(err)
			}
			lockPath := filepath.Join(filepath.Dir(project), "server.lock")
			before := mustRead(t, lockPath)
			carry(t, registry, "10.0.0")

			for _, locked := range []bool{true, false} {
				if err := svc.Install(t.Context(), project, locked); err != nil {
					t.Fatalf("install locked=%v: %v", locked, err)
				}
				if !bytes.Equal(before, mustRead(t, lockPath)) {
					t.Fatalf("install locked=%v changed the lock", locked)
				}
			}
			if notices, err := svc.UpdateCheck(t.Context(), project); err != nil || len(notices) != 0 {
				t.Fatalf("spurious update: %v %v", notices, err)
			}
			lock, err := lockfile.Decode(before)
			if err != nil || lock.Packages[0].Release != "v"+first || !strings.Contains(lock.Packages[0].URL, "/v"+first+"/") {
				t.Fatalf("lock source: %+v %v", lock.Packages, err)
			}
		})
	}
}

// A locked package declared again (a transitive dependency made direct) keeps
// its pinned release although resolution now prefers a stable one.
func TestAddKeepsPinnedReleaseForSameBytes(t *testing.T) {
	svc, registry, project := newFixture(t)
	registry.releases = nil
	carry(t, registry, "10.0.0-rc.1")
	source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}
	if err := svc.Add(t.Context(), project, source, Overrides{}); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(filepath.Dir(project), "server.lock")
	before := mustRead(t, lockPath)
	carry(t, registry, "10.0.0")
	editRuntimeProfile(t, project, func(p *manifest.Project) { delete(p.Dependencies, fixtureID) })
	if err := svc.Add(t.Context(), project, source, Overrides{}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, mustRead(t, lockPath)) {
		t.Fatalf("add moved the pin:\n%s", mustRead(t, lockPath))
	}
}
