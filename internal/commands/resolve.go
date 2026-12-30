package commands

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/runtime"
)

type resolution struct {
	lock            manifest.Lock
	packages        []install.Package
	restartFeatures map[string][]string
	runtimeData     []byte
	// decisions describes what this command records as accepted.
	decisions []string
	// origins says who attested the releases that the lock did not hold yet.
	origins []string
}

var errNoSource = errors.New("no release source")

func (s Service) resolve(ctx context.Context, p *profile, locked bool, preselected *github.Resolved, findingsOnly, writes bool) (resolution, func(), error) {
	cache := make(map[string]*github.Resolved)
	if preselected != nil {
		cache[preselected.Package.ID] = preselected
	}
	var result resolution
	cleanup := func() {
		for _, release := range cache {
			release.Close()
		}
	}
	run := func() error {
		// Empty for --locked, which refuses working copies.
		devs, err := p.devPackages(ctx)
		if err != nil {
			return err
		}
		manifestOf := func(id string) manifest.PackageManifest {
			if dev, ok := devs[id]; ok {
				return dev.Manifest
			}
			return cache[id].Package
		}
		pins := make(map[string]manifest.LockedPackage)
		for _, pin := range p.lock.Packages {
			pins[pin.ID] = pin
		}
		known := make(map[string][]string)
		if !locked {
			if known, err = p.repositories(); err != nil {
				return err
			}
		}
		// add may select another release carrying the locked bytes. The lock keeps
		// its own release.
		if preselected != nil {
			if pin, ok := pins[preselected.Package.ID]; ok && pin.Release != preselected.Root.Tag && samePinnedBytes(pin, preselected.Artifact) {
				delete(cache, preselected.Package.ID)
				preselected.Close()
			}
		}
		var requests []resolver.DependencyRequest
		if locked {
			if p.lockBytes == nil {
				return errors.New("install --locked requires an existing lockfile")
			}
			if !findingsOnly {
				if err := lockDisagreement(p.project, p.lock); err != nil {
					return err
				}
			}
			for _, pin := range p.lock.Packages {
				requests = append(requests, resolver.DependencyRequest{ID: pin.ID, Version: pin.Version, Source: resolver.RepositoryName(pin.Source), Path: pin.PackagePath})
			}
		} else {
			for id, dependency := range p.project.Dependencies {
				if dev, ok := devs[id]; ok {
					requests = append(requests, resolver.DependencyRequest{ID: id, Version: dev.Manifest.Version})
					continue
				}
				source := resolver.RepositoryName(dependency.Source)
				if source == "" {
					source = resolver.RepositoryName(p.project.Source.Repository)
				}
				requests = append(requests, resolver.DependencyRequest{ID: id, Version: dependency.Version, Source: source, Path: dependency.PackagePath})
			}
		}
		order, err := resolver.ResolveGraph(requests, func(request resolver.DependencyRequest) (manifest.PackageManifest, string, error) {
			if dev, ok := devs[request.ID]; ok {
				return dev.Manifest, dev.Artifact.PackagePath, nil
			}
			pin, pinned := pins[request.ID]
			pinned = pinned && request.Version == pin.Version && request.Source == resolver.RepositoryName(pin.Source)
			if locked && !pinned {
				return manifest.PackageManifest{}, "", errors.New("dependency has no matching exact lock entry")
			}
			if request.Source == "" {
				return manifest.PackageManifest{}, "", errors.New("dependency has no source repository")
			}
			selection := selector(request.Source, request.ID, request.Path, request.Version)
			if !locked {
				if dep := p.project.Dependencies[request.ID]; dep.Commit != "" {
					pinned = pinned && pin.Release == "ci-"+dep.Commit
					if !pinned {
						selection.Selector = dep.Commit
					}
				}
			}
			release := cache[request.ID]
			if release == nil {
				if s.Source == nil {
					return manifest.PackageManifest{}, "", errNoSource
				}
				var fetchErr error
				if pinned {
					if locked {
						release, fetchErr = s.Source.ResolveLocked(ctx, selection, pin)
					} else {
						release, fetchErr = s.Source.ResolveTag(ctx, selection, pin.Release)
					}
				} else {
					release, fetchErr = s.Source.Resolve(ctx, selection, proposedRuntimeTarget(p.project.Target))
				}
				if fetchErr != nil {
					return manifest.PackageManifest{}, "", fetchErr
				}
				cache[request.ID] = release
			}
			if release.Package.ID == runtimePackageID {
				return manifest.PackageManifest{}, "", errors.New("package ID mtmod.runtime is reserved for the bundled runtime")
			}
			if pinned {
				if err := verifyPin(pin, release); err != nil {
					return manifest.PackageManifest{}, "", err
				}
			}
			if err := sameRepository(request.ID, release.Signer, known[request.ID]); err != nil {
				return manifest.PackageManifest{}, "", err
			}
			if dep := p.project.Dependencies[request.ID]; !locked && dep.Asset != "" && dep.Asset != release.Artifact.Asset {
				return manifest.PackageManifest{}, "", fmt.Errorf("desired asset %q differs from released asset %q", dep.Asset, release.Artifact.Asset)
			}
			selectedPath := release.Artifact.PackagePath
			if selectedPath == "" {
				selectedPath = release.Artifact.PackageID
			}
			return release.Package, selectedPath, nil
		})
		if err != nil {
			return err
		}
		needsRuntime := false
		for _, request := range order {
			if manifestOf(request.ID).Engine.ModLoader != "" {
				needsRuntime = true
			}
		}
		effectiveTarget, err := p.gameTarget()
		if err != nil {
			return err
		}
		if needsRuntime {
			if effectiveTarget.ModLoaderVersion != "" && effectiveTarget.ModLoaderVersion != runtime.Version {
				return fmt.Errorf("target.mod_loader_version %s differs from bundled runtime %s", effectiveTarget.ModLoaderVersion, runtime.Version)
			}
			effectiveTarget = proposedRuntimeTarget(effectiveTarget)
		}
		target := effectiveTarget
		target.Root = ""
		result.lock = manifest.Lock{LockfileVersion: 1, Project: p.project.Project.Name, Target: target}
		if locked {
			result.lock = p.lock
		}
		var undecided blocked
		for _, request := range order {
			if dev, ok := devs[request.ID]; ok {
				if findingsOnly {
					s.printf("%s %s\n", request.ID, devMark(dev.path))
					continue
				}
				pkg, err := s.installDev(p, effectiveTarget, dev)
				if err != nil {
					return fmt.Errorf("%s: %w; nothing was installed", request.ID, err)
				}
				result.packages = append(result.packages, pkg)
				result.lock.Dev = append(result.lock.Dev, request.ID)
				continue
			}
			release := cache[request.ID]
			pkg := release.Package
			pin, pinned := pins[request.ID]
			if err := pkg.CheckTarget(effectiveTarget); err != nil && !findingsOnly {
				return fmt.Errorf("%s@%s: %w; nothing was installed", pkg.ID, pkg.Version, err)
			}
			if pkg.NeverStarts() {
				s.printf("WARNING: %s@%s will be installed but never started: it declares no mod_loader. Its author must add mod_loader = %q under [compatibility] and publish again\n", pkg.ID, pkg.Version, runtime.Requirement())
			}
			rating := compatibility.Evaluate(pkg, effectiveTarget)
			s.printf("%s@%s compatibility %s: %s\n", pkg.ID, pkg.Version, rating.Status, rating.Reason)
			strict := s.Strict || p.project.Install.StrictCompatibility
			acceptedBuild := ""
			if rating.UntestedEXE != "" && !findingsOnly {
				var build verdict
				acceptedBuild, build = s.reviewBuild(p.project.Security, p.project.Dependencies[pkg.ID].Security, strict, pkg.ID+"@"+pkg.Version, release.Artifact.ArchiveSHA256, rating)
				undecided.add(build)
			} else if err := rating.Check(strict); err != nil && !findingsOnly {
				return fmt.Errorf("%s: %w", pkg.ID, err)
			}
			// keep_replaced comes from the profile; lockDisagreement holds the
			// lock to it.
			keep := p.project.Dependencies[pkg.ID].KeepReplaced
			replaces, kept := splitReplaced(pkg, keep)
			if len(replaces) > 0 {
				s.printf("%s@%s replaces standalone UE4SS mods: %s (refused while UE4SS would load one)\n", pkg.ID, pkg.Version, strings.Join(replaces, ", "))
			}
			if len(kept) > 0 {
				s.printf("%s@%s leaves standalone UE4SS mods to the operator, keep_replaced: %s\n", pkg.ID, pkg.Version, strings.Join(kept, ", "))
			}
			contract, err := compatibility.ContractSHA256(pkg)
			if err != nil {
				return err
			}
			if pinned && pin.Version == request.Version && resolver.RepositoryName(pin.Source) == request.Source && pin.CompatibilityContractSHA256 != contract {
				return fmt.Errorf("%s: compatibility contract differs from lock", pkg.ID)
			}
			dependencies := exactDependencies(pkg)
			if locked && !slices.Equal(dependencies, pin.DependsOn) {
				return fmt.Errorf("%s: released dependency graph differs from lock", pkg.ID)
			}
			if pinned && pin.Version == request.Version && resolver.RepositoryName(pin.Source) == request.Source && !slices.Equal(dependencies, pin.DependsOn) {
				return fmt.Errorf("%s: dependency graph differs from lock", pkg.ID)
			}
			archive, err := install.VerifyArchive(release.ArchivePath, release.Artifact)
			if err != nil {
				return err
			}
			dependency, direct := p.project.Dependencies[pkg.ID]
			values := config.DependencyConfig{Features: dependency.Features, Values: dependency.Config, Schema: archive.Schema, Defaults: archive.Defaults}
			if len(release.ConfigSchema) != 0 {
				values.Schema = release.ConfigSchema
			}
			if locked {
				// A removed override shows only against the package defaults.
				if declared, err := config.Digest(pkg, values); !findingsOnly && (err != nil || declared != pin.ConfigSHA256) {
					return disagreement(pkg.ID + ": features or config differ")
				}
				values.Features, values.Values = pin.FeatureValues, pin.Config
			}
			effective, err := config.Resolve(pkg, values)
			if err != nil {
				return fmt.Errorf("%s: %w", pkg.ID, err)
			}
			digest, err := config.Digest(pkg, values)
			if err != nil {
				return err
			}
			enabled := enabledFeatures(effective)
			for _, name := range slices.Sorted(maps.Keys(effective.Features)) {
				if pkg.Features[name].RequiresRestart {
					if result.restartFeatures == nil {
						result.restartFeatures = make(map[string][]string)
					}
					result.restartFeatures[pkg.ID] = append(result.restartFeatures[pkg.ID], name)
				}
			}
			if locked && (pin.ConfigSHA256 != digest || !slices.Equal(pin.Features, enabled)) {
				return fmt.Errorf("%s: resolved configuration differs from lock", pkg.ID)
			}
			var same *manifest.LockedPackage
			if pinned && strings.EqualFold(pin.SHA256, release.Artifact.ArchiveSHA256) {
				same = &pin
			}
			scan, err := s.review(ctx, p.project.Security, dependency.Security, release, same, findingsOnly)
			if err != nil {
				return fmt.Errorf("%s: %w", pkg.ID, err)
			}
			undecided.add(scan)
			if !locked {
				policy := &p.project.Security
				if direct {
					policy = &dependency.Security
				}
				if len(scan.newFindings) > 0 || scan.newUnscanned {
					result.decisions = append(result.decisions, fmt.Sprintf("%s@%s, sha256 %s", pkg.ID, pkg.Version, release.Artifact.ArchiveSHA256))
				}
				if acceptedBuild != "" {
					result.decisions = append(result.decisions, fmt.Sprintf("%s@%s, sha256 %s, not tested with client EXE %s", pkg.ID, pkg.Version, release.Artifact.ArchiveSHA256, rating.UntestedEXE))
					policy.AllowUnknownBuild = append(policy.AllowUnknownBuild, acceptedBuild)
				}
				policy.AcknowledgeFindings = append(policy.AcknowledgeFindings, scan.newFindings...)
				if scan.newUnscanned {
					policy.AllowUnscanned = append(policy.AllowUnscanned, release.Artifact.ArchiveSHA256)
				}
				if direct {
					p.project.Dependencies[pkg.ID] = dependency
				}
				result.lock.Packages = append(result.lock.Packages, lockedPackage(release, request.Source, effectiveTarget, rating, dependency, effective, digest, contract, scan))
			}
			if origin := attestedBy(release.Signer); writes && !locked && !pinned && !slices.Contains(result.origins, origin) {
				result.origins = append(result.origins, origin)
			}
			archive.Manifest.Replaces = replaces
			result.packages = append(result.packages, install.Package{Archive: archive, Config: values, RepositoryID: release.Signer.RepositoryID})
		}
		if err := undecided.err(writes && !locked); err != nil {
			return err
		}
		if !findingsOnly {
			if err := s.rejectLegacyMods(p.target.Root, replacedMods(result.packages)); err != nil {
				return err
			}
		}
		return s.resolveRuntime(ctx, p, locked, needsRuntime, &result)
	}
	err := run()
	return result, cleanup, err
}

// lockedPackage describes a resolved package for the lock.
func lockedPackage(release *github.Resolved, source string, target manifest.Target, rating compatibility.CompatibilityResult, dependency manifest.Dependency, settings config.DependencyConfig, digest, contract string, scan verdict) manifest.LockedPackage {
	pkg := release.Package
	replaces, _ := splitReplaced(pkg, dependency.KeepReplaced)
	return manifest.LockedPackage{
		ID: pkg.ID, Version: pkg.Version, Source: "github:" + source, PackagePath: release.Artifact.PackagePath,
		Release: release.Root.Tag, Asset: release.Artifact.Asset, URL: release.ArchiveURL,
		ReleaseManifestSHA256: release.RootSHA256, PackageManifestSHA256: release.Artifact.PackageManifestSHA256,
		SHA256: release.Artifact.ArchiveSHA256, Size: release.Artifact.ArchiveSize,
		SourceRepositoryID: release.Signer.RepositoryID, SignerWorkflow: release.Signer.WorkflowRef, SignerDigest: release.Signer.WorkflowSHA,
		Features: enabledFeatures(settings), FeatureValues: settings.Features, Config: dependency.Config, ConfigSHA256: digest,
		DependsOn: exactDependencies(pkg), CompatibilityStatus: string(rating.Status), CompatibilityReason: rating.Reason,
		CompatibilityContractSHA256: contract, AcknowledgedFindings: scan.acknowledged, Scan: scan.scan,
		Replaces: replaces, KeepReplaced: dependency.KeepReplaced,
		RuntimeMod: pkg.Engine.ModLoader != "", ClientEXESHA256: target.ClientEXESHA256,
	}
}

func enabledFeatures(settings config.DependencyConfig) []string {
	var enabled []string
	for _, name := range slices.Sorted(maps.Keys(settings.Features)) {
		if settings.Features[name] {
			enabled = append(enabled, name)
		}
	}
	return enabled
}

func exactDependencies(pkg manifest.PackageManifest) []string {
	var dependencies []string
	for _, id := range slices.Sorted(maps.Keys(pkg.Dependencies)) {
		dependencies = append(dependencies, id+"@"+pkg.Dependencies[id])
	}
	return dependencies
}

// splitReplaced separates the standalone mods that a package replaces from
// those the operator keeps.
func splitReplaced(pkg manifest.PackageManifest, keep []string) (replaces, kept []string) {
	for _, name := range pkg.Replaces {
		if containsName(keep, name) {
			kept = append(kept, name)
		} else {
			replaces = append(replaces, name)
		}
	}
	return replaces, kept
}

// attestedBy says in one line who built a release and what released it.
func attestedBy(signer attest.Signer) string {
	_, tag, _ := strings.Cut(signer.WorkflowRef, "@refs/tags/")
	return fmt.Sprintf("Attested by GitHub: built by %s, released through Mod Federation %s", strings.TrimPrefix(signer.Repository, "https://"), tag)
}

func samePinnedBytes(pin manifest.LockedPackage, artifact manifest.ReleaseArtifact) bool {
	return pin.Version == artifact.Version && pin.PackagePath == artifact.PackagePath &&
		strings.EqualFold(pin.SHA256, artifact.ArchiveSHA256) &&
		strings.EqualFold(pin.PackageManifestSHA256, artifact.PackageManifestSHA256)
}

// RepositoryError means that a mod comes from another repository than the one it
// was installed from. That one may have been deleted and its name registered
// again by somebody else, so the names say nothing.
type RepositoryError struct {
	Mod, Repository, RepositoryID, KnownID string
}

func (e *RepositoryError) Error() string {
	return fmt.Sprintf("%s: %s is another repository than the one it was installed from (GitHub ID %s, installed from %s). "+
		"If you trust the new one, remove the mod with mtpm remove (or, if other mods need it, remove those), then add it again", e.Mod, e.Repository, e.RepositoryID, e.KnownID)
}

func sameRepository(id string, signer attest.Signer, known []string) error {
	for _, want := range known {
		if signer.RepositoryID != want {
			return &RepositoryError{id, signer.Repository, signer.RepositoryID, want}
		}
	}
	return nil
}

// repositories returns the GitHub IDs of the repositories that the lock and the
// installed state name for each package.
func (p *profile) repositories() (map[string][]string, error) {
	index, err := ownership.Load(p.ownershipPath)
	if err != nil {
		return nil, err
	}
	known := make(map[string][]string)
	if p.owns(index) {
		for id, repository := range index.Repositories {
			known[id] = append(known[id], repository)
		}
	}
	for _, pin := range p.lock.Packages {
		if pin.SourceRepositoryID != "" {
			known[pin.ID] = append(known[pin.ID], pin.SourceRepositoryID)
		}
	}
	return known, nil
}

func verifyPin(pin manifest.LockedPackage, release *github.Resolved) error {
	artifact := release.Artifact
	signer := release.Signer
	if source := "https://github.com/" + resolver.RepositoryName(pin.Source); !strings.EqualFold(signer.Repository, source) {
		return fmt.Errorf("%s: the release is attested for %s, but the lock names %s", pin.ID, signer.Repository, source)
	}
	if signer.RepositoryID != pin.SourceRepositoryID {
		return fmt.Errorf("%s: %s is another repository than the locked one (GitHub ID %s, locked %s); its name was taken over", pin.ID, signer.Repository, signer.RepositoryID, pin.SourceRepositoryID)
	}
	if pin.ID != artifact.PackageID || pin.Version != artifact.Version || pin.PackagePath != artifact.PackagePath ||
		pin.Release != release.Root.Tag || pin.Asset != artifact.Asset || !samePinnedArchiveURL(pin, release) ||
		!strings.EqualFold(pin.ReleaseManifestSHA256, release.RootSHA256) ||
		!strings.EqualFold(pin.PackageManifestSHA256, artifact.PackageManifestSHA256) ||
		!strings.EqualFold(pin.SHA256, artifact.ArchiveSHA256) || pin.Size != artifact.ArchiveSize {
		return fmt.Errorf("%s: release identity or digest differs from lock", pin.ID)
	}
	return nil
}

// CI retention can replace the transport artifact without changing the attested
// package identity. Every digest and size is still checked by verifyPin.
func samePinnedArchiveURL(pin manifest.LockedPackage, release *github.Resolved) bool {
	if pin.URL == release.ArchiveURL {
		return true
	}
	if !strings.HasPrefix(pin.Release, "ci-") || !resolver.IsCommit(strings.TrimPrefix(pin.Release, "ci-")) {
		return false
	}
	prefix := release.Root.Repository + "/actions/artifacts/"
	valid := func(raw string) bool {
		if !strings.HasPrefix(raw, prefix) {
			return false
		}
		id := strings.TrimPrefix(raw, prefix)
		n, err := strconv.ParseInt(id, 10, 64)
		return err == nil && n > 0 && strconv.FormatInt(n, 10) == id
	}
	return valid(pin.URL) && valid(release.ArchiveURL)
}
