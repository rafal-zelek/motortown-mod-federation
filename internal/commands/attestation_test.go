package commands

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

const attestedLine = "Attested by GitHub: built by github.com/publisher/repository, released through Mod Federation v1.2.3\n"

// attestAgain replaces the attestation of release 1.0.0.
func attestAgain(change func(*attesttest.Claims)) func(*fixtureRegistry) {
	return func(r *fixtureRegistry) { r.assets[2] = r.sigstore.AttestManifest(r.assets[1], change) }
}

func change(registry *fixtureRegistry, edit func(*fixtureRegistry)) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	edit(registry)
}

func TestAttestationIsShownOnceAndLocked(t *testing.T) {
	svc, _, project := newFixture(t)
	var output bytes.Buffer
	svc.Output = &output
	if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err != nil {
		t.Fatal(err)
	}
	if strings.Count(output.String(), "Attested") != 1 || !strings.Contains(output.String(), attestedLine) {
		t.Fatalf("output %q", output.String())
	}
	pin := readPin(t, project)
	if pin.SourceRepositoryID != attesttest.RepositoryID ||
		pin.SignerWorkflow != "rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml@refs/tags/v1.2.3" ||
		pin.SignerDigest != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("lock %+v", pin)
	}
	output.Reset()
	for _, locked := range []bool{true, false} {
		if err := svc.Install(t.Context(), project, locked); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(output.String(), "Attested") {
		t.Fatalf("already locked, but: %q", output.String())
	}
}

func TestUnattestedReleaseInstallsNothing(t *testing.T) {
	for name, test := range map[string]struct {
		want string
		edit func(*fixtureRegistry)
	}{
		"missing":          {"no GitHub attestation", func(r *fixtureRegistry) { delete(r.assets, 2) }},
		"wrong repository": {"belongs to the repository", attestAgain(func(c *attesttest.Claims) { c.Repository = "https://github.com/evil/mod" })},
		"not a release of Federation": {"only a release tag of Federation", attestAgain(func(c *attesttest.Claims) {
			c.Workflow = attesttest.Workflow + "@refs/heads/main"
		})},
		"changed package": {"size or SHA-256", func(r *fixtureRegistry) { r.assets[3][40] ^= 1 }},
	} {
		t.Run(name, func(t *testing.T) {
			// A new package, and a new server that has the lock already.
			svc, registry, project := newFixture(t)
			if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err != nil {
				t.Fatal(err)
			}
			server := newServer(t, project)
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			empty := filepath.Join(root, "server.toml")
			if err := Init(empty, manifest.Dedicated); err != nil {
				t.Fatal(err)
			}
			change(registry, test.edit)
			for path, err := range map[string]error{
				server: svc.Install(t.Context(), server, true),
				empty:  svc.Add(t.Context(), empty, demo("1.0.0"), Overrides{}),
			} {
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("want %q, got %v", test.want, err)
				}
				if _, err := os.Stat(demoFile(path)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("installed: %v", err)
				}
			}
		})
	}
}

// Someone registers the name of a repository that was deleted or renamed.
func TestLockedRepositoryTakenOver(t *testing.T) {
	svc, registry, project := newFixture(t)
	if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err != nil {
		t.Fatal(err)
	}
	change(registry, attestAgain(func(c *attesttest.Claims) { c.RepositoryID = "1" }))
	if err := svc.Install(t.Context(), newServer(t, project), true); err == nil || !strings.Contains(err.Error(), "its name was taken over") {
		t.Fatal(err)
	}
}

func TestOldLock(t *testing.T) {
	svc, _, project := newFixture(t)
	if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err != nil {
		t.Fatal(err)
	}
	old := "trust_policy_revision = 1\n" + string(mustRead(t, lockPathOf(project)))
	writeFile(t, lockPathOf(project), old)
	for name, run := range map[string]func() error{
		"install": func() error { return svc.Install(t.Context(), project, true) },
		"verify":  func() error { return svc.Inspect(t.Context(), project, true, false, false) },
	} {
		if err := run(); !errors.Is(err, manifest.ErrOldLock) || !strings.Contains(err.Error(), "mtpm install once without --locked") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if string(mustRead(t, lockPathOf(project))) != old {
		t.Fatal("--locked changed the lock")
	}
	for _, locked := range []bool{false, true} {
		if err := svc.Install(t.Context(), project, locked); err != nil {
			t.Fatalf("locked=%v: %v", locked, err)
		}
	}
	if readPin(t, project).SourceRepositoryID == "" {
		t.Fatal("the new lock has no attestation")
	}
}

// The embedded root of an old mtpm does not know the current Sigstore keys. The
// first command with network access learns them, and --locked then needs neither
// Sigstore nor the API.
func TestRefreshedRootServesLockedInstall(t *testing.T) {
	svc, registry, project := newFixture(t)
	mirror := attesttest.NewTUF(t)
	mirror.Publish(registry.sigstore.TrustedRoot(), time.Now().Add(time.Hour))
	useOldBinary := func() {
		svc.Trust = attest.NewVerifier(attest.Roots{Source: &attest.Source{
			Mirror: mirror.URL, TUFRoot: mirror.FirstRoot, Embedded: attesttest.New(t, "old").TrustedRoot(),
		}})
		svc.Source.(*github.Client).Trust = svc.Trust
	}
	stored := filepath.Join(filepath.Dir(project), ".mtpm", "sigstore", "trusted_root.json")

	useOldBinary()
	mirror.Down = true
	if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err == nil || !strings.Contains(err.Error(), "Allow HTTPS access to 127.0.0.1") {
		t.Fatalf("unknown keys while the host is down: %v", err)
	}
	mirror.Down = false
	useOldBinary()
	if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mustRead(t, stored), registry.sigstore.TrustedRoot()) {
		t.Fatal("stored another root")
	}

	net := observe(t, &svc)
	useOldBinary()
	forgetVerification(t, project)
	before := mirror.Requests
	if used, err := lockedInstall(t, svc, net, project); !used || err != nil {
		t.Fatalf("network=%v: %v", used, err)
	}
	// Another server has no stored root, and --locked does not look for one.
	useOldBinary()
	server := newServer(t, project)
	if _, err := lockedInstall(t, svc, net, server); err == nil || !strings.Contains(err.Error(), "trusted root") {
		t.Fatalf("unknown keys with --locked: %v", err)
	}
	if mirror.Requests != before {
		t.Fatal("--locked asked for a trusted root")
	}

	// Commands that only look do not write.
	useOldBinary()
	server = newServer(t, project)
	if err := svc.Inspect(t.Context(), server, false, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(server), ".mtpm")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("plan created .mtpm: %v", err)
	}
}
