package commands

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// publishNext publishes release 1.1.0 without findings from the repository with
// this GitHub ID and the same name.
func publishNext(t *testing.T, repositoryID string) func(*fixtureRegistry) {
	return func(r *fixtureRegistry) {
		root, err := manifest.ParseRelease(r.assets[4])
		check(t, err)
		root.Security = nil
		r.assets[4], err = manifest.CanonicalRelease(root)
		check(t, err)
		r.assets[5] = r.sigstore.AttestManifest(r.assets[4], func(c *attesttest.Claims) { c.RepositoryID = repositoryID })
	}
}

func wantTakeOver(t *testing.T, err error) {
	t.Helper()
	var changed *RepositoryError
	if !errors.As(err, &changed) || changed.RepositoryID != "1" || changed.KnownID != attesttest.RepositoryID {
		t.Fatalf("got %v", err)
	}
	for _, part := range []string{fixtureID, "GitHub ID 1,", attesttest.RepositoryID, "mtpm remove", "add it again"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("%q lacks %q", err, part)
		}
	}
}

// Someone registers the name of a deleted repository and publishes the next
// version of its mod, attested for the new repository.
func TestNewVersionFromAnotherRepository(t *testing.T) {
	install := func(t *testing.T) (Service, *fixtureRegistry, string) {
		svc, registry, project := newFixture(t)
		check(t, svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}))
		change(registry, publishNext(t, "1"))
		return svc, registry, project
	}
	for name, run := range map[string]func(*testing.T, Service, string) error{
		"update": func(t *testing.T, svc Service, project string) error {
			return svc.UpdateTo(t.Context(), project, fixtureID, "1.1.0")
		},
		"update --check": func(t *testing.T, svc Service, project string) error {
			notices, err := svc.UpdateCheck(t.Context(), project)
			if len(notices) != 0 {
				t.Fatalf("offered %v", notices)
			}
			return err
		},
		"plan": func(t *testing.T, svc Service, project string) error {
			editRuntimeProfile(t, project, func(p *manifest.Project) { setVersion(p, "1.1.0") })
			return svc.Inspect(t.Context(), project, false, true, false)
		},
		"edited version": func(t *testing.T, svc Service, project string) error {
			editRuntimeProfile(t, project, func(p *manifest.Project) { setVersion(p, "1.1.0") })
			return svc.Install(t.Context(), project, false)
		},
		"lost lock": func(t *testing.T, svc Service, project string) error {
			editRuntimeProfile(t, project, func(p *manifest.Project) { setVersion(p, "1.1.0") })
			check(t, os.Remove(lockPathOf(project)))
			return svc.Install(t.Context(), project, false)
		},
		"add of a mod that is present": func(t *testing.T, svc Service, project string) error {
			// As a dependency of another mod is: installed, but not declared.
			editRuntimeProfile(t, project, func(p *manifest.Project) { delete(p.Dependencies, fixtureID) })
			return svc.Add(t.Context(), project, demo("1.1.0"), Overrides{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _, project := install(t)
			wantTakeOver(t, run(t, svc, project))
			if data := mustRead(t, demoFile(project)); string(data) != "1.0.0" {
				t.Fatalf("installed %s", data)
			}
		})
	}
	t.Run("removed and added again", func(t *testing.T) {
		svc, _, project := install(t)
		check(t, svc.Remove(t.Context(), project, fixtureID))
		check(t, svc.Add(t.Context(), project, demo("1.1.0"), Overrides{}))
		if pin := readPin(t, project); pin.SourceRepositoryID != "1" {
			t.Fatalf("lock %+v", pin)
		}
	})
	t.Run("same repository", func(t *testing.T) {
		svc, registry, project := install(t)
		change(registry, publishNext(t, attesttest.RepositoryID))
		check(t, svc.UpdateTo(t.Context(), project, fixtureID, "1.1.0"))
	})
}

func setVersion(p *manifest.Project, version string) {
	dependency := p.Dependencies[fixtureID]
	dependency.Version = version
	p.Dependencies[fixtureID] = dependency
}

// The paths that already compared the repository keep doing so.
func TestSameVersionFromAnotherRepository(t *testing.T) {
	svc, registry, project := newFixture(t)
	check(t, svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}))
	change(registry, attestAgain(func(c *attesttest.Claims) { c.RepositoryID = "1" }))
	forgetVerification(t, project)
	lock := mustRead(t, lockPathOf(project))
	for name, err := range map[string]error{
		"locked":     svc.Install(t.Context(), newServer(t, project), true),
		"not locked": svc.Install(t.Context(), project, false),
	} {
		if err == nil || !strings.Contains(err.Error(), "its name was taken over") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if !bytes.Equal(lock, mustRead(t, lockPathOf(project))) {
		t.Fatal("the lock changed")
	}
}

func TestLauncherRefusesAnotherRepository(t *testing.T) {
	svc, registry, project := newFixture(t)
	check(t, svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}))
	change(registry, publishNext(t, "1"))
	release, err := svc.Source.Resolve(t.Context(), demo("1.1.0"), manifest.Target{})
	check(t, err)
	defer release.Close()
	release.Archive = mustRead(t, release.ArchivePath)
	svc.Root = filepath.Dir(project)
	wantTakeOver(t, svc.PreviewDirect(t.Context(), project, DirectChange{Install: []DirectPackage{{Release: release, Wanted: true, Security: manifest.SecurityPolicy{
		AllowUnscanned: []string{release.Artifact.ArchiveSHA256},
	}}}}))
}
