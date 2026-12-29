package release

import (
	"fmt"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

func validatePackages(packages []manifest.PackageManifest) error {
	versions := make(map[string]map[string]manifest.PackageManifest)
	for _, pkg := range packages {
		if versions[pkg.ID] == nil {
			versions[pkg.ID] = make(map[string]manifest.PackageManifest)
		}
		if _, exists := versions[pkg.ID][pkg.Version]; exists {
			return fmt.Errorf("duplicate package %s@%s", pkg.ID, pkg.Version)
		}
		versions[pkg.ID][pkg.Version] = pkg
	}
	for _, pkg := range packages {
		claims, err := dependencyClaims(pkg, versions, make(map[string]string), make(map[string]bool))
		if err != nil {
			return err
		}
		if err := ownership.CheckConflict(ownership.Index{}, claims); err != nil {
			return fmt.Errorf("package %s@%s and its exact dependencies: %w", pkg.ID, pkg.Version, err)
		}
	}
	return nil
}

func dependencyClaims(pkg manifest.PackageManifest, versions map[string]map[string]manifest.PackageManifest, selected map[string]string, visiting map[string]bool) ([]ownership.Claim, error) {
	identity := pkg.ID + "@" + pkg.Version
	if visiting[identity] {
		return nil, fmt.Errorf("cyclic exact dependency at %s", identity)
	}
	if version, exists := selected[pkg.ID]; exists {
		if version != pkg.Version {
			return nil, fmt.Errorf("conflicting exact dependencies %s@%s and %s", pkg.ID, version, identity)
		}
		return nil, nil
	}
	selected[pkg.ID] = pkg.Version
	visiting[identity] = true
	defer delete(visiting, identity)
	var claims []ownership.Claim
	for _, mapping := range pkg.ManagedPaths {
		if err := archive.ValidatePath(mapping.Target); err != nil {
			return nil, err
		}
		claim := ownership.Claim{Package: pkg.ID, Path: mapping.Target, Kind: mapping.Strategy}
		if !ownership.Shared(mapping.Strategy) {
			claims = append(claims, claim)
			continue
		}
		keys := mapping.Keys
		if mapping.Strategy == ownership.OwnedLines {
			keys = mapping.Lines
		}
		for _, key := range keys {
			claim.Key = key
			if mapping.Strategy == ownership.JSONKeys {
				claim.Key = config.JSONKey(key)
			}
			claims = append(claims, claim)
		}
	}
	for dependency, version := range pkg.Dependencies {
		available := versions[dependency]
		if available == nil || pkg.DependencySources[dependency] != "" {
			continue
		}
		target, ok := available[version]
		if !ok {
			return nil, fmt.Errorf("%s requires %s@%s but its declared release version differs", identity, dependency, version)
		}
		children, err := dependencyClaims(target, versions, selected, visiting)
		if err != nil {
			return nil, err
		}
		claims = append(claims, children...)
	}
	return claims, nil
}

func validateCompatibility(pkg manifest.PackageManifest) error {
	for _, span := range pkg.Compatibility {
		if span.Status == compatibility.Tested {
			return fmt.Errorf("package %s: declare exact build evidence under tested_builds and use supported or untested for ranges", pkg.ID)
		}
		if span.Status != compatibility.Supported || strings.TrimSpace(span.Reason) != "" {
			continue
		}
		minimum, err := compatibility.ParseBuild(span.MinBuild)
		if err != nil {
			return err
		}
		maximum, err := compatibility.ParseBuild(span.MaxBuild)
		if err != nil {
			return err
		}
		supported := false
		for _, raw := range pkg.TestedBuilds {
			build, err := compatibility.ParseBuild(raw)
			if err != nil {
				return err
			}
			if compatibility.Compare(minimum, build) <= 0 && compatibility.Compare(maximum, build) >= 0 {
				supported = true
				break
			}
		}
		if !supported {
			return fmt.Errorf("package %s: supported range %s..%s requires a tested build or a reason documenting evidence", pkg.ID, span.MinBuild, span.MaxBuild)
		}
	}
	return nil
}
