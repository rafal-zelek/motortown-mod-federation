package commands

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
	"github.com/rafal-zelek/motortown-mod-federation/runtime"
)

type resolution struct {
	lock            manifest.Lock
	packages        []install.Package
	restartFeatures map[string][]string
	runtimeArchive  string
	// decisions describes the scan results this command records as accepted.
	decisions []string
}

func (s Service) resolve(ctx context.Context, p *profile, locked bool, preselected *github.Resolved, findingsOnly, writes bool) (resolution, func(), error) {
	cache := make(map[string]*github.Resolved)
	if preselected != nil {
		cache[preselected.Package.ID] = preselected
	}
	var result resolution
	cleanup := func() {
		if result.runtimeArchive != "" {
			os.Remove(result.runtimeArchive)
		}
		for _, release := range cache {
			release.Close()
		}
	}
	run := func() error {
		pins := make(map[string]manifest.LockedPackage)
		for _, pin := range p.lock.Packages {
			pins[pin.ID] = pin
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
				source := resolver.RepositoryName(dependency.Source)
				if source == "" {
					source = resolver.RepositoryName(p.project.Source.Repository)
				}
				requests = append(requests, resolver.DependencyRequest{ID: id, Version: dependency.Version, Source: source, Path: dependency.PackagePath})
			}
		}
		order, err := resolver.ResolveGraph(requests, func(request resolver.DependencyRequest) (manifest.PackageManifest, string, error) {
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
					return manifest.PackageManifest{}, "", errors.New("trusted release source is required")
				}
				var fetchErr error
				if pinned {
					if locked {
						release, fetchErr = s.Source.ResolveLocked(ctx, selection, pin)
					} else {
						release, fetchErr = s.Source.ResolveTag(ctx, selection, pin.Release)
					}
					// A commit dependency names its build, so only a rebuild replaces it.
					if retiredKey(fetchErr) && p.project.Dependencies[request.ID].Commit == "" {
						if locked {
							return manifest.PackageManifest{}, "", fmt.Errorf("locked release cannot be installed: %w; run install without --locked to move the lock to a currently signed release of the same bytes", fetchErr)
						}
						release, fetchErr = s.repin(ctx, selection, pin, proposedRuntimeTarget(p.project.Target), fetchErr)
						pinned = false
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
			if dep := p.project.Dependencies[request.ID]; !locked && dep.Asset != "" && dep.Asset != release.Artifact.Asset {
				return manifest.PackageManifest{}, "", fmt.Errorf("desired asset %q differs from signed asset %q", dep.Asset, release.Artifact.Asset)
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
			if cache[request.ID].Package.Engine.ModLoader != "" {
				needsRuntime = true
			}
		}
		effectiveTarget := p.project.Target
		if needsRuntime {
			if effectiveTarget.ModLoaderVersion != "" && effectiveTarget.ModLoaderVersion != runtime.Version {
				return fmt.Errorf("target.mod_loader_version %s differs from bundled runtime %s", effectiveTarget.ModLoaderVersion, runtime.Version)
			}
			effectiveTarget = proposedRuntimeTarget(effectiveTarget)
		}
		target := effectiveTarget
		target.Root = ""
		result.lock = manifest.Lock{LockfileVersion: 1, Project: p.project.Project.Name, Target: target, TrustPolicyRevision: s.TrustRevision}
		if locked {
			result.lock = p.lock
		}
		var undecided blocked
		for _, request := range order {
			release := cache[request.ID]
			pkg := release.Package
			pin, pinned := pins[request.ID]
			rating := compatibility.Evaluate(pkg, effectiveTarget)
			s.printf("%s@%s compatibility %s: %s\n", pkg.ID, pkg.Version, rating.Status, rating.Reason)
			if err := rating.Check(s.Strict || p.project.Install.StrictCompatibility); err != nil && !findingsOnly {
				return fmt.Errorf("%s: %w", pkg.ID, err)
			}
			// keep_replaced comes from the profile; lockDisagreement holds the
			// lock to it.
			keep := p.project.Dependencies[pkg.ID].KeepReplaced
			var replaces, kept []string
			for _, name := range pkg.Replaces {
				if containsName(keep, name) {
					kept = append(kept, name)
				} else {
					replaces = append(replaces, name)
				}
			}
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
			var dependencies []string
			for _, id := range slices.Sorted(maps.Keys(pkg.Dependencies)) {
				dependencies = append(dependencies, id+"@"+pkg.Dependencies[id])
			}
			if locked && !slices.Equal(dependencies, pin.DependsOn) {
				return fmt.Errorf("%s: signed dependency graph differs from lock", pkg.ID)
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
			var enabled []string
			for _, name := range slices.Sorted(maps.Keys(effective.Features)) {
				if effective.Features[name] {
					enabled = append(enabled, name)
				}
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
				policy.AcknowledgeFindings = append(policy.AcknowledgeFindings, scan.newFindings...)
				if scan.newUnscanned {
					policy.AllowUnscanned = append(policy.AllowUnscanned, release.Artifact.ArchiveSHA256)
				}
				if direct {
					p.project.Dependencies[pkg.ID] = dependency
				}
				result.lock.Packages = append(result.lock.Packages, manifest.LockedPackage{
					ID: pkg.ID, Version: pkg.Version, Source: "github:" + request.Source, PackagePath: release.Artifact.PackagePath,
					Release: release.Root.Tag, Asset: release.Artifact.Asset, URL: release.ArchiveURL,
					ReleaseManifestSHA256: release.RootSHA256, PackageManifestSHA256: release.Artifact.PackageManifestSHA256,
					SHA256: release.Artifact.ArchiveSHA256, Size: release.Artifact.ArchiveSize, SignatureKey: release.Root.Signature.KeyID,
					Features: enabled, FeatureValues: effective.Features, Config: dependency.Config, ConfigSHA256: digest,
					DependsOn: dependencies, CompatibilityStatus: string(rating.Status), CompatibilityReason: rating.Reason,
					CompatibilityContractSHA256: contract, AcknowledgedFindings: scan.acknowledged, Scan: scan.scan,
					Replaces: replaces, KeepReplaced: dependency.KeepReplaced,
				})
			}
			archive.Manifest.Replaces = replaces
			result.packages = append(result.packages, install.Package{Archive: archive, Config: values})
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

func retiredKey(err error) bool {
	return errors.Is(err, signing.ErrRevokedKey) || errors.Is(err, signing.ErrExpiredKey)
}

// repin finds the locked package bytes in a release signed with a current key
// after the pinned release's key was retired for the given reason.
func (s Service) repin(ctx context.Context, selection resolver.SourceSelector, pin manifest.LockedPackage, target manifest.Target, reason error) (*github.Resolved, error) {
	release, err := s.Source.Resolve(ctx, selection, target)
	if err != nil {
		return nil, fmt.Errorf("locked release %q cannot be installed and has no usable replacement: %w", pin.Release, err)
	}
	if release.Artifact.PackageID != pin.ID || release.Artifact.ArchiveSize != pin.Size || !samePinnedBytes(pin, release.Artifact) {
		release.Close()
		return nil, fmt.Errorf("release %q carries different package bytes than the locked release: %w", release.Root.Tag, reason)
	}
	s.printf("WARNING: %s: locked %v; using release %q with identical package bytes\n", pin.ID, reason, release.Root.Tag)
	return release, nil
}

func samePinnedBytes(pin manifest.LockedPackage, artifact manifest.ReleaseArtifact) bool {
	return pin.Version == artifact.Version && pin.PackagePath == artifact.PackagePath &&
		strings.EqualFold(pin.SHA256, artifact.ArchiveSHA256) &&
		strings.EqualFold(pin.PackageManifestSHA256, artifact.PackageManifestSHA256)
}

func verifyPin(pin manifest.LockedPackage, release *github.Resolved) error {
	artifact := release.Artifact
	if release.Root.Signature == nil ||
		pin.ID != artifact.PackageID || pin.Version != artifact.Version || pin.PackagePath != artifact.PackagePath ||
		pin.Release != release.Root.Tag || pin.Asset != artifact.Asset || !samePinnedArchiveURL(pin, release) ||
		!strings.EqualFold(pin.ReleaseManifestSHA256, release.RootSHA256) ||
		!strings.EqualFold(pin.PackageManifestSHA256, artifact.PackageManifestSHA256) ||
		!strings.EqualFold(pin.SHA256, artifact.ArchiveSHA256) || pin.Size != artifact.ArchiveSize ||
		pin.SignatureKey != release.Root.Signature.KeyID {
		return fmt.Errorf("%s: signed release identity or digest differs from lock", pin.ID)
	}
	return nil
}

// CI retention can replace the transport artifact without changing authenticated
// package identity. Every signed digest and size is still checked by verifyPin.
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
