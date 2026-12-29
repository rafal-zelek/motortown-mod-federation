package resolver

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// DependencyRequest identifies an exact package. Source is a repository name.
type DependencyRequest struct {
	ID, Version, Source, Path string
}

// ResolveGraph loads manifests in deterministic order and returns packages with
// dependencies before dependents. Load must verify each manifest before use.
func ResolveGraph(requests []DependencyRequest, load func(DependencyRequest) (manifest.PackageManifest, string, error)) ([]DependencyRequest, error) {
	roots := make(map[string]DependencyRequest, len(requests))
	for _, request := range requests {
		request.Source = RepositoryName(request.Source)
		if !IsExactVersion(request.Version) {
			return nil, fmt.Errorf("package %s requires an exact version", request.ID)
		}
		if _, exists := roots[request.ID]; exists {
			return nil, fmt.Errorf("duplicate root package %s", request.ID)
		}
		roots[request.ID] = request
	}
	resolved := make(map[string]DependencyRequest)
	active := make(map[string]bool)
	var order []DependencyRequest
	var visit func(DependencyRequest) error
	visit = func(request DependencyRequest) error {
		if root, exists := roots[request.ID]; exists {
			if root.Version != request.Version || root.Source != request.Source || (root.Path != "" && request.Path != "" && root.Path != request.Path) {
				return fmt.Errorf("conflicting exact requirements for %s: %s@%s and %s@%s", request.ID, root.Source, root.Version, request.Source, request.Version)
			}
			if request.Path == "" {
				request.Path = root.Path
			}
		}
		if active[request.ID] {
			return fmt.Errorf("dependency cycle involving %s", request.ID)
		}
		if previous, exists := resolved[request.ID]; exists {
			if previous.Version != request.Version || previous.Source != request.Source || (request.Path != "" && previous.Path != request.Path) {
				return fmt.Errorf("conflicting exact requirements for %s: %s@%s and %s@%s", request.ID, previous.Source, previous.Version, request.Source, request.Version)
			}
			return nil
		}
		pkg, selectedPath, err := load(request)
		if err != nil {
			return fmt.Errorf("resolve %s@%s: %w", request.ID, request.Version, err)
		}
		if pkg.ID != request.ID || pkg.Version != request.Version {
			return fmt.Errorf("requested %s@%s, verified %s@%s", request.ID, request.Version, pkg.ID, pkg.Version)
		}
		if request.Path != "" && selectedPath != request.Path {
			return fmt.Errorf("requested %s at package path %q, verified %q", request.ID, request.Path, selectedPath)
		}
		request.Path = selectedPath
		resolved[request.ID] = request
		active[request.ID] = true
		for _, id := range slices.Sorted(maps.Keys(pkg.Dependencies)) {
			child := DependencyRequest{ID: id, Version: pkg.Dependencies[id], Source: request.Source}
			if raw := pkg.DependencySources[id]; raw != "" {
				url := strings.Replace(raw, "github:", "https://github.com/", 1)
				source, err := ParseSourceURL(url + "@" + child.Version)
				if err != nil {
					return fmt.Errorf("invalid signed source for %s: %w", id, err)
				}
				child.Source, child.Path = RepositoryName(source.RepositoryURL), source.PackagePath
			}
			if err := visit(child); err != nil {
				return err
			}
		}
		delete(active, request.ID)
		order = append(order, request)
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(roots)) {
		if err := visit(roots[id]); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// RepositoryName normalizes repository references used in project and lock files.
func RepositoryName(value string) string {
	return strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(value), "github:"), "https://github.com/")
}
