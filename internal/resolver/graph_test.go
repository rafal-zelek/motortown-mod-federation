package resolver

import (
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

func TestResolveGraph(t *testing.T) {
	root := DependencyRequest{ID: "a", Version: "1.0.0", Source: "publisher/repository"}
	other := DependencyRequest{ID: "b", Version: "1.0.0", Source: "publisher/repository"}
	for _, test := range []struct {
		name         string
		requests     []DependencyRequest
		aDeps, bDeps map[string]string
		wantError    string
	}{
		{name: "topological order", requests: []DependencyRequest{root, other}, aDeps: map[string]string{"b": "1.0.0"}},
		{name: "cycle", requests: []DependencyRequest{root}, aDeps: map[string]string{"b": "1.0.0"}, bDeps: map[string]string{"a": "1.0.0"}, wantError: "cycle"},
		{name: "duplicate", requests: []DependencyRequest{root, root}, wantError: "duplicate"},
		{name: "exact conflict", requests: []DependencyRequest{root, other}, aDeps: map[string]string{"b": "2.0.0"}, wantError: "conflicting exact"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := []string{}
			got, err := ResolveGraph(test.requests, func(r DependencyRequest) (manifest.PackageManifest, string, error) {
				calls = append(calls, r.ID)
				deps := test.aDeps
				if r.ID == "b" {
					deps = test.bDeps
				}
				return manifest.PackageManifest{ID: r.ID, Version: r.Version, Dependencies: deps}, "", nil
			})
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("error %v, want %q", err, test.wantError)
				}
			} else if err != nil || !slices.Equal(got, []DependencyRequest{other, root}) || !slices.Equal(calls, []string{"a", "b"}) {
				t.Fatalf("order %v, calls %v, error %v", got, calls, err)
			}
		})
	}
}

func TestResolveGraphUsesSignedDependencySourcePath(t *testing.T) {
	request := DependencyRequest{ID: "frontend", Version: "1.0.0", Source: "first/repository"}
	order, err := ResolveGraph([]DependencyRequest{request}, func(next DependencyRequest) (manifest.PackageManifest, string, error) {
		pkg := manifest.PackageManifest{ID: next.ID, Version: next.Version}
		switch next.ID {
		case "frontend":
			pkg.Dependencies = map[string]string{"library": "1.2.3"}
			pkg.DependencySources = map[string]string{"library": "github:Second/Repository/Runtime/Library"}
			return pkg, "frontend", nil
		case "library":
			if next.Source != "second/repository" || next.Path != "Runtime/Library" {
				t.Fatalf("signed dependency locator lost: %#v", next)
			}
			return pkg, "Runtime/Library", nil
		default:
			t.Fatalf("unexpected dependency %#v", next)
			return pkg, "", nil
		}
	})
	if err != nil || len(order) != 2 || order[0].ID != "library" {
		t.Fatalf("order %v, error %v", order, err)
	}
}
