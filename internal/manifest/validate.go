package manifest

import (
	"fmt"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
)

func validatePackage(pkg PackageManifest) error {
	if err := ValidateExactVersion(pkg.Version); err != nil {
		return fmt.Errorf("version: %w", err)
	}
	if err := validateTargets(pkg); err != nil {
		return err
	}
	if err := ValidateReplaces(pkg.Replaces); err != nil {
		return fmt.Errorf("replaces%w", err)
	}
	if pkg.Engine.ModLoader != "" {
		if _, err := semver.NewConstraint(pkg.Engine.ModLoader); err != nil {
			return fmt.Errorf("engine.mod_loader: invalid SemVer range: %w", err)
		}
	}
	if pkg.Engine.LoaderVersion != "" {
		if pkg.Engine.Loader == "" {
			return fmt.Errorf("engine.loader: required with loader_version")
		}
		if err := ValidateExactVersion(pkg.Engine.LoaderVersion); err != nil {
			return fmt.Errorf("engine.loader_version: %w", err)
		}
	}
	for id, version := range pkg.Dependencies {
		if err := ValidateExactVersion(version); err != nil {
			return fmt.Errorf("dependencies.%s: %w", id, err)
		}
		if id == pkg.ID {
			return fmt.Errorf("dependencies.%s: self-dependency", id)
		}
	}
	for id, source := range pkg.DependencySources {
		if _, ok := pkg.Dependencies[id]; !ok {
			return fmt.Errorf("dependency_sources.%s: no declared dependency", id)
		}
		path := repositoryName(source)
		if err := validatePackagePath(path); err != nil {
			return fmt.Errorf("dependency_sources.%s: %w", id, err)
		}
	}
	for i, raw := range pkg.TestedBuilds {
		if _, err := ParseBuild(raw); err != nil {
			return fmt.Errorf("tested_builds[%d]: %w", i, err)
		}
	}
	for i, r := range pkg.Compatibility {
		if r.Status != "tested" && r.Status != "supported" && r.Status != "untested" {
			return fmt.Errorf("compatibility[%d].status: expected supported, tested or untested", i)
		}
		if err := validateBuildRange(r, pkg.Engine.Game); err != nil {
			return fmt.Errorf("compatibility[%d].%w", i, err)
		}
	}
	for i, r := range pkg.KnownIncompatible {
		if r.Status != "" && r.Status != "incompatible" {
			return fmt.Errorf("known_incompatible[%d].status: expected incompatible", i)
		}
		if err := validateBuildRange(r, pkg.Engine.Game); err != nil {
			return fmt.Errorf("known_incompatible[%d].%w", i, err)
		}
	}
	for id, feature := range pkg.Features {
		if !packageID.MatchString(id) {
			return fmt.Errorf("features.%s: invalid feature name", id)
		}
		names := append(append([]string(nil), feature.RequiresFeatures...), feature.ConflictsWith...)
		for _, related := range names {
			if _, exists := pkg.Features[related]; !exists || related == id {
				return fmt.Errorf("features.%s: invalid feature reference %q", id, related)
			}
		}
	}
	if pkg.Config.Schema != "" || pkg.Config.Defaults != "" || len(pkg.Config.Render) > 0 || len(pkg.Config.Migrations) > 0 {
		if err := ValidateRelativePath(pkg.Config.Schema); err != nil {
			return fmt.Errorf("config.schema: %w", err)
		}
		if pkg.Config.SchemaSHA256 == "" {
			return fmt.Errorf("config.schema_sha256: required with config")
		}
		if pkg.Config.Defaults != "" {
			if err := ValidateRelativePath(pkg.Config.Defaults); err != nil {
				return fmt.Errorf("config.defaults: %w", err)
			}
		}
	}
	for i, render := range pkg.Config.Render {
		if err := ValidateRelativePath(render.Path); err != nil {
			return fmt.Errorf("config.render[%d].path: %w", i, err)
		}
		if len(render.Keys) == 0 {
			return fmt.Errorf("config.render[%d].keys: expected at least one key mapping", i)
		}
	}
	for i, mapping := range pkg.ManagedPaths {
		prefix := fmt.Sprintf("managed_paths[%d]", i)
		if err := ValidateRelativePath(mapping.Source); err != nil {
			return fmt.Errorf("%s.source: %w", prefix, err)
		}
		if err := ValidateRelativePath(mapping.Target); err != nil {
			return fmt.Errorf("%s.target: %w", prefix, err)
		}
		if (mapping.Strategy == "ini-keys" || mapping.Strategy == "json-keys") && len(mapping.Keys) == 0 {
			return fmt.Errorf("%s.keys: strategy %q requires owned keys", prefix, mapping.Strategy)
		}
		if mapping.Strategy == "owned-lines" && len(mapping.Lines) == 0 {
			return fmt.Errorf("%s.lines: owned-lines requires owned lines", prefix)
		}
		for _, exclude := range mapping.Exclude {
			if err := ValidateRelativePath(exclude); err != nil {
				return fmt.Errorf("%s.exclude: %w", prefix, err)
			}
			if mapping.Strategy != "directory" || !strings.HasPrefix(exclude, mapping.Source+"/") {
				return fmt.Errorf("%s.exclude: %q must be within its source directory", prefix, exclude)
			}
		}
	}
	return nil
}

func validateBuildRange(r BuildRange, game string) error {
	if r.Game != "" && r.Game != game {
		return fmt.Errorf("game: %q differs from engine.game %q", r.Game, game)
	}
	min, err := ParseBuild(r.MinBuild)
	if err != nil {
		return fmt.Errorf("min_build: %w", err)
	}
	max, err := ParseBuild(r.MaxBuild)
	if err != nil {
		return fmt.Errorf("max_build: %w", err)
	}
	if CompareBuild(min, max) > 0 {
		return fmt.Errorf("max_build: %q is below min_build %q", r.MaxBuild, r.MinBuild)
	}
	return nil
}

func validateRelease(root ReleaseRoot) error {
	if err := ValidateExactVersion(root.Release); err != nil {
		return fmt.Errorf("release: %w", err)
	}
	if err := validateRepository(root.Repository); err != nil {
		return fmt.Errorf("repository: %w", err)
	}
	if err := ValidateReleaseTag(root.Tag); err != nil {
		return fmt.Errorf("tag: %w", err)
	}
	ids, assets := map[string]bool{}, map[string]bool{}
	paths := map[string]string{}
	for i, artifact := range root.Artifacts {
		prefix := fmt.Sprintf("artifacts[%d]", i)
		if err := ValidateExactVersion(artifact.Version); err != nil {
			return fmt.Errorf("%s.version: %w", prefix, err)
		}
		if err := validateAsset(artifact.Asset); err != nil {
			return fmt.Errorf("%s.asset: %w", prefix, err)
		}
		if err := ValidateRelativePath(artifact.ManifestPath); err != nil {
			return fmt.Errorf("%s.manifestPath: %w", prefix, err)
		}
		path := artifact.PackagePath
		if path == "" {
			path = artifact.PackageID
		}
		if err := validatePackagePath(path); err != nil {
			return fmt.Errorf("%s.packagePath: %w", prefix, err)
		}
		if owner, exists := paths[path]; exists && owner != artifact.PackageID {
			return fmt.Errorf("%s.packagePath: package path %q already names package %q", prefix, path, owner)
		}
		paths[path] = artifact.PackageID
		asset := strings.ToLower(artifact.Asset)
		idVersion := artifact.PackageID + "@" + artifact.Version
		if ids[idVersion] {
			return fmt.Errorf("%s.packageId: duplicate package ID %q", prefix, artifact.PackageID)
		}
		if assets[asset] {
			return fmt.Errorf("%s.asset: duplicate asset %q", prefix, artifact.Asset)
		}
		ids[idVersion], assets[asset] = true, true
		if artifact.ConfigSchema != nil {
			if err := ValidateRelativePath(artifact.ConfigSchema.Asset); err != nil {
				return fmt.Errorf("%s.configSchema.asset: %w", prefix, err)
			}
		}
	}
	if root.Security == nil {
		return nil
	}
	for name, asset := range map[string]*ReleaseAsset{"sbom": root.Security.SBOM, "provenance": root.Security.Provenance} {
		if asset != nil {
			if err := validateAsset(asset.Asset); err != nil {
				return fmt.Errorf("security.%s.asset: %w", name, err)
			}
		}
	}
	for i, scan := range root.Security.ScanAttestations {
		if err := validateAsset(scan.ReportAsset); err != nil {
			return fmt.Errorf("security.scanAttestations[%d].reportAsset: %w", i, err)
		}
		for _, asset := range scan.CoversArtifacts {
			if !assets[strings.ToLower(asset)] {
				return fmt.Errorf("security.scanAttestations[%d].coversArtifacts: unknown asset %q", i, asset)
			}
		}
	}
	for i, finding := range root.Security.Findings {
		if _, err := time.Parse(time.RFC3339, finding.ObservedAt); err != nil {
			return fmt.Errorf("security.findings[%d].observedAt: %w", i, err)
		}
		if finding.AuthorDisposition != nil {
			if _, err := time.Parse(time.RFC3339, finding.AuthorDisposition.ReviewedAt); err != nil {
				return fmt.Errorf("security.findings[%d].authorDisposition.reviewedAt: %w", i, err)
			}
		}
	}
	return nil
}
