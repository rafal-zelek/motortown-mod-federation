package commands

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

func TestInstallSaysThatAModWithoutLoaderRequirementNeverStarts(t *testing.T) {
	svc, registry, project := newFixture(t)
	rewritePackages(t, registry, func(pkg *manifest.PackageManifest) {
		pkg.ManagedPaths = []manifest.ManagedPath{{Source: "payload", Target: "mtmod/mods/" + pkg.ID, Strategy: "directory"}}
	})
	var out bytes.Buffer
	svc.Output = &out
	source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}
	if err := svc.Add(t.Context(), project, source, Overrides{}); err != nil {
		t.Fatal(err)
	}
	if want := "WARNING: publisher.demo@1.0.0 will be installed but never started"; !strings.Contains(out.String(), want) {
		t.Fatalf("missing %q in %q", want, out.String())
	}
}
