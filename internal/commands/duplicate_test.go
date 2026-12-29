package commands

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

// carry publishes the 1.0.0 package bytes again in another product release.
func carry(t *testing.T, registry *fixtureRegistry, product string) {
	t.Helper()
	carryAs(t, registry, product, 1, ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
}

// carryAs publishes the package whose fixture root is asset rootID under key.
func carryAs(t *testing.T, registry *fixtureRegistry, product string, rootID int, key ed25519.PrivateKey) {
	t.Helper()
	registry.mu.Lock()
	defer registry.mu.Unlock()
	root, err := manifest.ParseRelease(registry.assets[rootID])
	if err != nil {
		t.Fatal(err)
	}
	root.Release, root.Tag = product, "v"+product
	root.Signature.KeyID = signing.KeyID(key.Public().(ed25519.PublicKey))
	data, err := manifest.CanonicalRelease(root)
	if err != nil {
		t.Fatal(err)
	}
	base := 100 * (len(registry.releases) + 1)
	registry.assets[base] = data
	registry.assets[base+1] = ed25519.Sign(key, data)
	registry.assets[base+2] = registry.assets[rootID+2]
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

func TestLockMovesFromRetiredReleaseToSameBytes(t *testing.T) {
	source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}
	// setup locks v1.0.0, then trusts a second key and revokes the first.
	setup := func(t *testing.T) (Service, *fixtureRegistry, string, string, ed25519.PrivateKey) {
		svc, registry, project := newFixture(t)
		registry.releases = nil
		carry(t, registry, "1.0.0")
		if err := svc.Add(t.Context(), project, source, Overrides{}); err != nil {
			t.Fatal(err)
		}
		public, current, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		keyring := svc.Source.(*github.Client).Keyring
		keyring.Keys = append(keyring.Keys, signing.Key{ID: signing.KeyID(public), Repository: fixtureRepo,
			PublicKey: public, Status: signing.Active, IntroducedRevision: 1})
		keyring.Keys[0].Status = signing.Revoked
		return svc, registry, project, filepath.Join(filepath.Dir(project), "server.lock"), current
	}

	for name, move := range map[string]func(*testing.T, Service, string) error{
		"install": func(t *testing.T, svc Service, project string) error { return svc.Install(t.Context(), project, false) },
		"add": func(t *testing.T, svc Service, project string) error {
			editRuntimeProfile(t, project, func(p *manifest.Project) { delete(p.Dependencies, fixtureID) })
			return svc.Add(t.Context(), project, source, Overrides{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, registry, project, lockPath, current := setup(t)
			carryAs(t, registry, "1.1.0", 1, current)
			before := mustRead(t, lockPath)

			err := svc.Install(t.Context(), project, true)
			if !errors.Is(err, signing.ErrRevokedKey) || !strings.Contains(err.Error(), "without --locked") {
				t.Fatalf("locked install: %v", err)
			}
			if !bytes.Equal(before, mustRead(t, lockPath)) {
				t.Fatal("locked install rewrote the lock")
			}

			var output bytes.Buffer
			svc.Output = &output
			if err := move(t, svc, project); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(output.String(), "v1.0.0") || !strings.Contains(output.String(), "v1.1.0") ||
				strings.Contains(output.String(), "Restart required") {
				t.Fatalf("output: %s", output.String())
			}
			old, err := lockfile.Decode(before)
			if err != nil {
				t.Fatal(err)
			}
			moved, err := lockfile.Decode(mustRead(t, lockPath))
			if err != nil {
				t.Fatal(err)
			}
			want, got := &old.Packages[0], moved.Packages[0]
			if got.Release != "v1.1.0" || !strings.Contains(got.URL, "/v1.1.0/") || got.ReleaseManifestSHA256 == want.ReleaseManifestSHA256 ||
				got.SignatureKey != signing.KeyID(current.Public().(ed25519.PublicKey)) {
				t.Fatalf("lock source: %+v", got)
			}
			// Nothing else changes, package hashes included.
			want.Release, want.URL, want.ReleaseManifestSHA256, want.SignatureKey = got.Release, got.URL, got.ReleaseManifestSHA256, got.SignatureKey
			if !reflect.DeepEqual(old, moved) {
				t.Fatalf("lock changed beyond its source:\n%+v\n%+v", old, moved)
			}
			forgetVerification(t, project)
			if err := svc.Install(t.Context(), project, true); err != nil {
				t.Fatalf("locked install after the move: %v", err)
			}

			// The holder of the revoked key cannot affect the moved lock.
			after := mustRead(t, lockPath)
			retired := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
			replaceArchive(t, registry)
			carryAs(t, registry, "1.2.0", 1, retired)
			carryAs(t, registry, "1.3.0", 4, retired)
			for _, locked := range []bool{true, false} {
				forgetVerification(t, project)
				if err := svc.Install(t.Context(), project, locked); err != nil {
					t.Fatalf("install locked=%v beside hostile releases: %v", locked, err)
				}
				if !bytes.Equal(after, mustRead(t, lockPath)) {
					t.Fatalf("hostile releases moved the lock, locked=%v", locked)
				}
			}
		})
	}

	for _, test := range []struct {
		name, want string
		publish    func(*testing.T, *fixtureRegistry, ed25519.PrivateKey)
	}{
		{"no current carrier", "re-publish the package", func(*testing.T, *fixtureRegistry, ed25519.PrivateKey) {}},
		{"different bytes", "different contents", func(t *testing.T, registry *fixtureRegistry, current ed25519.PrivateKey) {
			replaceArchive(t, registry)
			carryAs(t, registry, "1.1.0", 1, current)
		}},
		{"retired release rewritten to other current bytes", "different package bytes than the locked release", func(t *testing.T, registry *fixtureRegistry, current ed25519.PrivateKey) {
			replaceArchive(t, registry)
			registry.releases = nil
			carry(t, registry, "1.0.0")
			carryAs(t, registry, "1.1.0", 1, current)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, registry, project, lockPath, current := setup(t)
			test.publish(t, registry, current)
			before := mustRead(t, lockPath)
			for _, locked := range []bool{true, false} {
				want := test.want
				if locked {
					want = "without --locked"
				}
				if err := svc.Install(t.Context(), project, locked); !errors.Is(err, signing.ErrRevokedKey) || !strings.Contains(err.Error(), want) {
					t.Fatalf("locked=%v: %v", locked, err)
				}
				if !bytes.Equal(before, mustRead(t, lockPath)) {
					t.Fatalf("locked=%v rewrote the lock", locked)
				}
			}
		})
	}
}

// replaceArchive changes the 1.0.0 fixture package without changing its version.
func replaceArchive(t *testing.T, registry *fixtureRegistry) {
	t.Helper()
	registry.mu.Lock()
	defer registry.mu.Unlock()
	root, err := manifest.ParseRelease(registry.assets[1])
	if err != nil {
		t.Fatal(err)
	}
	// A one-byte ZIP comment. Release 1.0.0 keeps its own archive and root.
	archive := append(bytes.Clone(registry.assets[3]), 'x')
	archive[len(archive)-3] = 1
	root.Artifacts[0].ArchiveSHA256, root.Artifacts[0].ArchiveSize = hash(archive), int64(len(archive))
	data, err := manifest.CanonicalRelease(root)
	if err != nil {
		t.Fatal(err)
	}
	registry.assets[1], registry.assets[3] = data, archive
}
