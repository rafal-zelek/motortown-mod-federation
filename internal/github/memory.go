package github

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// ErrOtherRelease means that the attestation is valid, but the release does not
// hold what was asked for.
var ErrOtherRelease = errors.New("the release contains something else")

// ErrTooLarge means that a package is larger than the release that holds it.
var ErrTooLarge = errors.New("a package is larger than the release that holds it")

// maxUnpacked bounds a package in a release that is in memory. mtmod stores
// packages uncompressed there, so one that grows is made to fill the memory.
func maxUnpacked(envelope int64) int64 { return envelope + 1<<20 }

// Wanted names one package of a release that the caller has downloaded.
type Wanted struct {
	// Repository is the URL the release came from, and RepositoryID the GitHub ID
	// it must have, if it is known already.
	Repository, RepositoryID string
	Tag, PackageID           string
	// Version is exact. Empty takes the newest one in the release.
	Version string
	// Target must be among the targets of the package.
	Target manifest.Target
}

// ReadEnvelope verifies a release in memory and returns one of its packages. It
// uses no GitHub API and, like ResolveLocked, does not ask which commit the tag
// names now: the attestation covers the tag, the commit and all bytes.
func (c *Client) ReadEnvelope(ctx context.Context, envelope []byte, want Wanted) (*Resolved, error) {
	zipped, err := zip.NewReader(bytes.NewReader(envelope), int64(len(envelope)))
	if err != nil {
		return nil, fmt.Errorf("invalid Federation envelope: %w", err)
	}
	if len(zipped.File) > maxEnvelopeEntries {
		return nil, errors.New("GitHub artifact envelope has too many entries")
	}
	if err := archive.ValidateEntries(zipped); err != nil {
		return nil, fmt.Errorf("invalid Federation envelope: %w", err)
	}
	for _, name := range []string{manifestAsset, fedrelease.AttestationName} {
		if _, err := fs.Stat(zipped, name); errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoAttestation
		}
	}
	session, release := session{bundle: zipped, direct: true}, release{Tag: want.Tag}
	attested, err := c.attestedRoot(ctx, session, want.Repository, want.RepositoryID, release)
	if err != nil {
		return nil, fmt.Errorf("GitHub release %q: %w", want.Tag, err)
	}
	selector := resolver.SourceSelector{PackageID: want.PackageID, Selector: want.Version}
	artifacts, err := resolver.SelectSourceArtifacts(attested.root, selector)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOtherRelease, err)
	}
	var best *Resolved
	for _, artifact := range artifacts {
		if artifact.ArchiveSize > maxUnpacked(int64(len(envelope))) {
			return nil, fmt.Errorf("%w: %s", ErrTooLarge, artifact.Asset)
		}
		item := candidate{release: release, root: attested.root, rootHash: manifest.SHA256(attested.payload), signer: attested.signer, artifact: artifact}
		resolved, err := item.read(ctx, session)
		if err != nil {
			return nil, err
		}
		if resolved.Package.CheckTarget(want.Target) == nil && (best == nil || newer(artifact.Version, best.Artifact.Version)) {
			best = resolved
		}
	}
	if best == nil {
		return nil, fmt.Errorf("%w: %s has no package for target %q", ErrOtherRelease, want.PackageID, want.Target.Kind())
	}
	return best, nil
}

func newer(a, b string) bool {
	left, right := versionFromTag(a), versionFromTag(b)
	return left != nil && right != nil && left.GreaterThan(right)
}

// read is fetch for a release in memory.
func (c candidate) read(ctx context.Context, session session) (*Resolved, error) {
	data, err := session.bytes(ctx, c.release, c.artifact.Asset, c.artifact.ArchiveSize)
	if err != nil {
		return nil, fmt.Errorf("asset %q: %w", c.artifact.Asset, err)
	}
	if int64(len(data)) != c.artifact.ArchiveSize || manifest.SHA256(data) != c.artifact.ArchiveSHA256 {
		return nil, fmt.Errorf("asset %q does not match the size or SHA-256 in the attested release manifest", c.artifact.Asset)
	}
	result := &Resolved{Root: c.root, Artifact: c.artifact, RootSHA256: c.rootHash, Signer: c.signer, Archive: data,
		ArchiveURL: c.root.Repository + "/releases/download/" + url.PathEscape(c.root.Tag) + "/" + EnvelopeName}
	zipped, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if result.Package, result.ConfigSchema, err = readPackage(zipped, c.artifact); err != nil {
		return nil, err
	}
	result.Scan, err = c.scan(ctx, session)
	return result, err
}

// Peek reads what a package in a release asks for, without verifying anything.
// It only serves to decide what else to download; ReadEnvelope decides the rest.
func Peek(envelope []byte, id, version string) (manifest.PackageManifest, error) {
	var none manifest.PackageManifest
	zipped, err := zip.NewReader(bytes.NewReader(envelope), int64(len(envelope)))
	if err != nil {
		return none, err
	}
	data, err := archive.ReadEntry(zipped, manifestAsset)
	if err != nil {
		return none, err
	}
	root, err := manifest.ParseRelease(data)
	if err != nil {
		return none, err
	}
	for _, artifact := range root.Artifacts {
		if artifact.PackageID != id || artifact.Version != version {
			continue
		}
		file, err := zipped.Open(artifact.Asset)
		if err != nil {
			return none, err
		}
		defer file.Close()
		inner, err := io.ReadAll(io.LimitReader(file, min(artifact.ArchiveSize, maxUnpacked(int64(len(envelope))))))
		if err != nil {
			return none, err
		}
		pkg, err := zip.NewReader(bytes.NewReader(inner), int64(len(inner)))
		if err != nil {
			return none, err
		}
		raw, err := archive.ReadEntry(pkg, artifact.ManifestPath)
		if err != nil {
			return none, err
		}
		return manifest.ParsePackage(raw)
	}
	return none, resolver.ErrPackageNotFound
}
