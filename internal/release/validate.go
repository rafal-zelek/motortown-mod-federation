package release

import (
	"fmt"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

type claim struct {
	ownership.Claim
	excluded []string
}

func validatePackages(packages []manifest.PackageManifest) error {
	versions := make(map[string]map[string]manifest.PackageManifest)
	var claims []claim
	for _, pkg := range packages {
		if versions[pkg.ID] == nil {
			versions[pkg.ID] = make(map[string]manifest.PackageManifest)
		}
		if _, exists := versions[pkg.ID][pkg.Version]; exists {
			return fmt.Errorf("duplicate package %s@%s", pkg.ID, pkg.Version)
		}
		versions[pkg.ID][pkg.Version] = pkg
		for _, mapping := range pkg.ManagedPaths {
			if err := archive.ValidatePath(mapping.Target); err != nil {
				return err
			}
			current := claim{Claim: ownership.Claim{Package: pkg.ID + "@" + pkg.Version, Path: mapping.Target, Kind: mapping.Strategy}}
			var items []claim
			if ownership.Shared(mapping.Strategy) {
				keys := mapping.Keys
				if mapping.Strategy == ownership.OwnedLines {
					keys = mapping.Lines
				}
				for _, key := range keys {
					current.Key = key
					items = append(items, current)
				}
			} else {
				for _, exclude := range mapping.Exclude {
					current.excluded = append(current.excluded, mapping.Target+strings.TrimPrefix(exclude, mapping.Source))
				}
				items = append(items, current)
			}
			for _, item := range items {
				if err := ownership.CheckConflict(ownership.Index{}, []ownership.Claim{item.Claim}); err != nil {
					return err
				}
				for _, old := range claims {
					otherID, _, _ := strings.Cut(old.Package, "@")
					if (otherID == pkg.ID && old.Package != item.Package) || excludes(item, old.Path) || excludes(old, item.Path) {
						continue
					}
					if err := ownership.CheckConflict(ownership.Index{}, []ownership.Claim{old.Claim, item.Claim}); err != nil {
						return err
					}
				}
				claims = append(claims, item)
			}
		}
	}
	visiting := make(map[string]bool)
	visited := make(map[string]bool)
	var visit func(pkg manifest.PackageManifest) error
	visit = func(pkg manifest.PackageManifest) error {
		identity := pkg.ID + "@" + pkg.Version
		if visiting[identity] {
			return fmt.Errorf("cyclic exact dependency at %s", identity)
		}
		if visited[identity] {
			return nil
		}
		visiting[identity] = true
		for dependency, version := range pkg.Dependencies {
			available := versions[dependency]
			if available == nil || pkg.DependencySources[dependency] != "" {
				continue
			}
			target, ok := available[version]
			if !ok {
				return fmt.Errorf("%s requires %s@%s but its declared release version differs", identity, dependency, version)
			}
			if err := visit(target); err != nil {
				return err
			}
		}
		delete(visiting, identity)
		visited[identity] = true
		return nil
	}
	for _, pkg := range packages {
		if err := visit(pkg); err != nil {
			return err
		}
	}
	return nil
}

func excludes(owner claim, path string) bool {
	for _, exclude := range owner.excluded {
		if path == exclude || strings.HasPrefix(path, exclude+"/") {
			return true
		}
	}
	return false
}
