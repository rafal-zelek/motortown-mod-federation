package github

import (
	"fmt"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// An unchanged package is carried byte-identically by later product releases.
// Releases with equal packageIdentity are interchangeable.
type packageIdentity struct{ id, path, version, archive, manifest string }

func identityOf(a manifest.ReleaseArtifact) packageIdentity {
	path := a.PackagePath
	if path == "" {
		path = a.PackageID
	}
	return packageIdentity{a.PackageID, path, a.Version, a.ArchiveSHA256, a.PackageManifestSHA256}
}

// preferred orders signed releases carrying the same package: a stable product
// release before a prerelease, then the oldest product version (the first to
// publish those bytes, so newer releases do not move the choice), then the
// version text and the tag. Tags are unique in a repository, so the order is
// total. The channel comes from the signed version, never from GitHub's
// unsigned prerelease flag.
func preferred(a, b manifest.ReleaseRoot) bool {
	av, _ := semver.StrictNewVersion(a.Release)
	bv, _ := semver.StrictNewVersion(b.Release)
	if aStable, bStable := av.Prerelease() == "", bv.Prerelease() == ""; aStable != bStable {
		return aStable
	}
	if relation := av.Compare(bv); relation != 0 {
		return relation < 0
	}
	if a.Release != b.Release {
		return a.Release < b.Release
	}
	return a.Tag < b.Tag
}

// interchangeable rejects an exact version whose signed releases disagree. All
// candidates have already passed signature verification.
func interchangeable(version string, candidates []candidate) error {
	first := candidates[0]
	for _, item := range candidates {
		if item.selectionError != nil {
			return fmt.Errorf("GitHub release %q: %w", item.release.Tag, item.selectionError)
		}
		if identityOf(item.artifact) != identityOf(first.artifact) {
			return fmt.Errorf("exact package version %q occurs in multiple releases with different contents: %q and %q (package ID, path, archive or manifest SHA-256 differ)",
				version, first.root.Tag, item.root.Tag)
		}
	}
	return nil
}

// newestCarrier is the highest product version among the validly signed releases
// of these package bytes, or nil if there is none. Rollback checks use it, not
// the older release chosen for download.
func newestCarrier(candidates []candidate, artifact manifest.ReleaseArtifact) *semver.Version {
	var newest *semver.Version
	for _, item := range candidates {
		if item.selectionError != nil || identityOf(item.artifact) != identityOf(artifact) {
			continue
		}
		if version, err := semver.StrictNewVersion(item.root.Release); err == nil && (newest == nil || version.GreaterThan(newest)) {
			newest = version
		}
	}
	return newest
}
