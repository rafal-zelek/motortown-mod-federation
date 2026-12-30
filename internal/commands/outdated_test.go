package commands

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// noFinalSource has no final release of the packages it names; the value is
// the newest prerelease, if any.
type noFinalSource struct {
	ReleaseSource
	newest map[string]string
}

func (s noFinalSource) Resolve(ctx context.Context, source resolver.SourceSelector, target manifest.Target) (*github.Resolved, error) {
	if newest, ok := s.newest[source.PackageID]; ok {
		return nil, &github.NoFinalReleaseError{Selector: source.Selector, Newest: newest}
	}
	return s.ReleaseSource.Resolve(ctx, source, target)
}

func TestUpdateCheckContinuesPastModWithoutFinalRelease(t *testing.T) {
	svc, _, project := newFixture(t)
	source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}
	if err := svc.Add(t.Context(), project, source, Overrides{}); err != nil {
		t.Fatal(err)
	}
	editRuntimeProfile(t, project, func(p *manifest.Project) {
		for _, id := range []string{"publisher.alpha", "publisher.beta"} {
			dep := p.Dependencies[fixtureID]
			dep.Version, dep.PackagePath = "0.1.0-rc.1", id
			p.Dependencies[id] = dep
		}
	})
	svc.Source = noFinalSource{svc.Source, map[string]string{"publisher.alpha": "0.1.0-rc.2", "publisher.beta": "0.1.0-rc.1"}}
	notices, err := svc.UpdateCheck(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, notice := range notices {
		lines = append(lines, notice.String())
	}
	want := []string{
		"publisher.alpha 0.1.0-rc.1: no newer final release; newest prerelease is 0.1.0-rc.2",
		"publisher.beta 0.1.0-rc.1: no newer final release",
		"publisher.demo 1.0.0 -> 1.1.0",
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("lines %q, want %q", lines, want)
	}
	// Any other failure still fails the check.
	svc.Source = failingSource{svc.Source}
	if _, err := svc.UpdateCheck(t.Context(), project); !errors.Is(err, errBroken) {
		t.Fatalf("got %v", err)
	}
}

var errBroken = errors.New("broken")

type failingSource struct{ ReleaseSource }

func (failingSource) Resolve(context.Context, resolver.SourceSelector, manifest.Target) (*github.Resolved, error) {
	return nil, errBroken
}
