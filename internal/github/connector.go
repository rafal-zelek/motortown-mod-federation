package github

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

type Client struct {
	HTTPClient  *http.Client
	APIBaseURL  string
	Credentials credentialStore
	// Trust verifies the attestation of every release that is read.
	Trust *attest.Verifier
	// NeverLatest stops publish from making a release the repository's latest one.
	NeverLatest bool
}

type Resolved struct {
	Root        manifest.ReleaseRoot
	Artifact    manifest.ReleaseArtifact
	Package     manifest.PackageManifest
	RootSHA256  string
	ArchivePath string
	// Archive holds the package instead of ArchivePath, for a release that was
	// read from memory.
	Archive      []byte
	ArchiveURL   string
	ConfigSchema []byte
	// Signer is who attested the release.
	Signer attest.Signer
	// Scan is the conclusive VirusTotal report in the attested release, or nil.
	Scan *vt.VTReport
}

func (r *Resolved) Close() error {
	if r.ArchivePath == "" {
		return nil
	}
	err := os.Remove(r.ArchivePath)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		r.ArchivePath = ""
		return nil
	}
	return err
}

type candidate struct {
	release        release
	root           manifest.ReleaseRoot
	rootHash       string
	signer         attest.Signer
	artifact       manifest.ReleaseArtifact
	selectionError error
}

const federationPrefix = "federation-"

func (c *Client) Resolve(ctx context.Context, source resolver.SourceSelector, target manifest.Target) (*Resolved, error) {
	session, source, err := c.sourceSession(source)
	if err != nil {
		return nil, err
	}
	if resolver.IsCommit(source.Selector) {
		return c.resolveSnapshot(ctx, session, source)
	}
	exact := resolver.IsExactVersion(source.Selector)
	if exact {
		for _, tag := range []string{federationPrefix + "v" + source.Selector, "v" + source.Selector, source.Selector} {
			r, err := session.tag(ctx, tag)
			if errors.Is(err, errNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if !r.published() {
				continue
			}
			candidate, err := c.readCandidates(ctx, session, source, r)
			if errors.Is(err, resolver.ErrPackageNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			return candidate[0].fetch(ctx, session)
		}
	}
	var candidates []candidate
	var listed []release
	const pageSize = 100
	for page := 1; ; page++ {
		var releases []release
		err := session.json(ctx, fmt.Sprintf("/releases?per_page=%d&page=%d", pageSize, page), &releases)
		if err != nil {
			return nil, err
		}
		listed = append(listed, releases...)
		for _, release := range releases {
			if !release.published() || (!exact && release.Prerelease) {
				continue
			}
			item, err := c.readCandidates(ctx, session, source, release)
			if errors.Is(err, resolver.ErrPackageNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			candidates = append(candidates, item...)
		}
		if len(releases) < pageSize {
			break
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, _ := semver.StrictNewVersion(candidates[i].artifact.Version)
		b, _ := semver.StrictNewVersion(candidates[j].artifact.Version)
		if !exact && source.PackagePath == "" && source.PackageID == "" {
			aRelease, _ := semver.StrictNewVersion(candidates[i].root.Release)
			bRelease, _ := semver.StrictNewVersion(candidates[j].root.Release)
			if relation := aRelease.Compare(bRelease); relation != 0 {
				return relation > 0
			}
		}
		if relation := a.Compare(b); relation != 0 {
			return relation > 0
		}
		return preferred(candidates[i].root, candidates[j].root)
	})
	if len(candidates) == 0 {
		if source.Selector == resolver.Latest {
			newest := c.newestPrerelease(ctx, session, source, listed)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, &NoFinalReleaseError{Selector: source.Selector, Newest: newest}
		}
		return nil, fmt.Errorf("no release matches %q: %w", source.Selector, resolver.ErrPackageNotFound)
	}
	if exact {
		if err := interchangeable(source.Selector, candidates); err != nil {
			return nil, err
		}
	}
	if source.Selector == resolver.LatestCompatible {
		return fetchCompatible(ctx, session, candidates, target)
	}
	return candidates[0].fetch(ctx, session)
}

// NoFinalReleaseError says that the latest selector found prereleases only, or
// nothing at all, for the package.
type NoFinalReleaseError struct {
	Selector string
	// Newest is the newest attested prerelease of the package, or empty.
	Newest string
}

func (e *NoFinalReleaseError) Error() string {
	return fmt.Sprintf("no release matches %q: %v", e.Selector, resolver.ErrPackageNotFound)
}

func (e *NoFinalReleaseError) Unwrap() error { return resolver.ErrPackageNotFound }

// newestPrerelease only informs the operator, so a release that cannot be read
// is left out.
func (c *Client) newestPrerelease(ctx context.Context, session session, source resolver.SourceSelector, releases []release) string {
	source.Selector = ""
	var newest *semver.Version
	for _, release := range releases {
		if !release.published() {
			continue
		}
		items, err := c.readCandidates(ctx, session, source, release)
		if err != nil {
			continue
		}
		for _, item := range items {
			version, err := semver.StrictNewVersion(item.artifact.Version)
			if item.selectionError == nil && err == nil && version.Prerelease() != "" && (newest == nil || version.GreaterThan(newest)) {
				newest = version
			}
		}
	}
	if newest == nil {
		return ""
	}
	return newest.Original()
}

// ResolveTag fetches the literal pinned release and exact package version.
func (c *Client) ResolveTag(ctx context.Context, source resolver.SourceSelector, tag string) (*Resolved, error) {
	if !resolver.IsExactVersion(source.Selector) {
		return nil, errors.New("pinned GitHub release requires an exact package version")
	}
	session, source, err := c.sourceSession(source)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(tag, "ci-") && resolver.IsCommit(strings.TrimPrefix(tag, "ci-")) {
		source.Selector = strings.TrimPrefix(tag, "ci-")
		return c.resolveSnapshot(ctx, session, source)
	}
	r, err := session.tag(ctx, tag)
	if err != nil {
		return nil, err
	}
	return c.fetchRelease(ctx, session, source, r)
}

// ResolveLocked fetches the release a lock pins. It reads the plain release
// downloads, which need no REST API request, and verifies them like ResolveTag.
// The caller compares the result with the pin. Only the CI artifact of a commit
// needs the REST API.
//
// Unlike ResolveTag, it does not ask which commit the tag names now: the pinned
// digest of the release manifest already fixes the commit and all files.
func (c *Client) ResolveLocked(ctx context.Context, source resolver.SourceSelector, pin manifest.LockedPackage) (*Resolved, error) {
	if strings.HasPrefix(pin.Release, "ci-") && resolver.IsCommit(strings.TrimPrefix(pin.Release, "ci-")) {
		return c.ResolveTag(ctx, source, pin.Release)
	}
	if !resolver.IsExactVersion(source.Selector) {
		return nil, errors.New("pinned GitHub release requires an exact package version")
	}
	if err := manifest.ValidateReleaseTag(pin.Release); err != nil {
		return nil, err
	}
	api, parsed, err := c.sourceSession(source)
	if err != nil {
		return nil, err
	}
	return c.fetchRelease(ctx, api.downloads(), parsed, release{Tag: pin.Release})
}

// fetchRelease verifies one release and its selected package, downloading the
// Federation envelope once for both.
func (c *Client) fetchRelease(ctx context.Context, session session, source resolver.SourceSelector, r release) (*Resolved, error) {
	session, cleanup, err := session.releaseEnvelope(ctx, r)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	item, err := c.readCandidates(ctx, session, source, r)
	if err != nil {
		return nil, err
	}
	return item[0].fetch(ctx, session)
}

func (c *Client) sourceSession(source resolver.SourceSelector) (session, resolver.SourceSelector, error) {
	raw := source.RepositoryURL
	if source.PackagePath != "" {
		raw += "/" + source.PackagePath
	}
	parsed, err := resolver.ParseSourceURL(raw + "@" + source.Selector)
	if err != nil {
		return session{}, source, err
	}
	if !strings.EqualFold(parsed.RepositoryURL, source.RepositoryURL) || parsed.PackagePath != source.PackagePath {
		return session{}, source, errors.New("GitHub repository and package path must be separate")
	}
	parsed.PackageID = source.PackageID
	session, err := c.session(parsed.RepositoryURL)
	return session, parsed, err
}

func (s session) tag(ctx context.Context, tag string) (release, error) {
	if tag == "" || tag == "." || tag == ".." {
		return release{}, errors.New("invalid GitHub release tag")
	}
	var result release
	if err := s.json(ctx, "/releases/tags/"+url.PathEscape(tag), &result); err != nil {
		return release{}, err
	}
	if result.Tag != tag || result.Draft {
		return release{}, errors.New("GitHub returned an unexpected release tag or a draft")
	}
	return result, nil
}

// published reports whether GitHub shows a release that carries Federation
// files. Other releases of the repository do not matter here.
func (r release) published() bool {
	if r.Draft {
		return false
	}
	for _, asset := range r.Assets {
		if asset.Name == EnvelopeName {
			return true
		}
	}
	return false
}

func (c *Client) readCandidates(ctx context.Context, session session, source resolver.SourceSelector, release release) ([]candidate, error) {
	if session.bundle == nil {
		var cleanup func()
		var err error
		session, cleanup, err = session.releaseEnvelope(ctx, release)
		if err != nil {
			return nil, err
		}
		defer cleanup()
	}
	attested, err := c.readAttestedRoot(ctx, session, source.RepositoryURL, release)
	if err != nil {
		return nil, err
	}
	if !session.direct && !isSnapshot(release) {
		var commit struct {
			SHA string `json:"sha"`
		}
		if err := session.json(ctx, "/commits/"+url.PathEscape("refs/tags/"+release.Tag), &commit); err != nil {
			return nil, fmt.Errorf("resolve GitHub tag commit: %w", err)
		}
		if !strings.EqualFold(attested.root.Commit, commit.SHA) {
			return nil, fmt.Errorf("GitHub release %q: the tag now names another commit than the attested release", release.Tag)
		}
	}
	root, rootHash := attested.root, manifest.SHA256(attested.payload)
	if (source.Selector == resolver.Latest || source.Selector == resolver.LatestCompatible) && !release.Prerelease {
		version, err := semver.StrictNewVersion(root.Release)
		if err != nil {
			return nil, err
		}
		if version.Prerelease() != "" {
			return nil, resolver.ErrPackageNotFound
		}
	}
	artifacts, err := resolver.SelectSourceArtifacts(root, source)
	if errors.Is(err, resolver.ErrAmbiguousPackage) {
		return []candidate{{
			release: release, root: root, rootHash: rootHash, signer: attested.signer, selectionError: err,
			artifact: manifest.ReleaseArtifact{Version: root.Release},
		}}, nil
	}
	if err != nil {
		return nil, err
	}
	results := make([]candidate, 0, len(artifacts))
	for _, artifact := range artifacts {
		if source.Selector == resolver.Latest || source.Selector == resolver.LatestCompatible {
			version, err := semver.StrictNewVersion(artifact.Version)
			if err != nil {
				return nil, err
			}
			if version.Prerelease() != "" {
				continue
			}
		}
		results = append(results, candidate{release: release, root: root, rootHash: rootHash, signer: attested.signer, artifact: artifact})
	}
	if len(results) == 0 {
		return nil, resolver.ErrPackageNotFound
	}
	return results, nil
}

func versionFromTag(tag string) *semver.Version {
	version, _ := semver.StrictNewVersion(strings.TrimPrefix(strings.TrimPrefix(tag, federationPrefix), "v"))
	return version
}

func fetchCompatible(ctx context.Context, session session, candidates []candidate, target manifest.Target) (*Resolved, error) {
	var best *Resolved
	bestRank := 0
	seen := make(map[packageIdentity]bool)
	for _, item := range candidates {
		// A later release with the same bytes cannot rank differently.
		if seen[identityOf(item.artifact)] {
			continue
		}
		result, err := item.fetch(ctx, session)
		if err != nil {
			if best != nil {
				best.Close()
			}
			return nil, err
		}
		seen[identityOf(item.artifact)] = true
		rating := compatibility.Evaluate(result.Package, target)
		if !rating.EligibleForLatestCompatible() {
			result.Close()
			continue
		}
		rank := 0
		switch rating.Status {
		case "tested":
			rank = 4
		case "supported":
			rank = 3
		case "untested":
			rank = 2
		case "unknown":
			rank = 1
		}
		if rank <= bestRank {
			result.Close()
			continue
		}
		if best != nil {
			best.Close()
		}
		best, bestRank = result, rank
		if bestRank == 4 {
			break
		}
	}
	if best == nil {
		return nil, errors.New("no compatible package release")
	}
	return best, nil
}

func (c candidate) fetch(ctx context.Context, session session) (_ *Resolved, resultErr error) {
	if c.selectionError != nil {
		return nil, c.selectionError
	}
	if session.bundle == nil {
		var cleanup func()
		var err error
		session, cleanup, err = session.releaseEnvelope(ctx, c.release)
		if err != nil {
			return nil, err
		}
		defer cleanup()
		root, err := session.bytes(ctx, c.release, manifestAsset, maxMetadata)
		if err != nil || manifest.SHA256(root) != c.rootHash {
			return nil, errors.New("Federation envelope changed after release discovery")
		}
	}
	body, err := session.download(ctx, c.release, c.artifact.Asset)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	file, err := os.CreateTemp("", "mtpm-package-*.zip")
	if err != nil {
		return nil, err
	}
	result := &Resolved{Root: c.root, Artifact: c.artifact, RootSHA256: c.rootHash, Signer: c.signer, ArchivePath: file.Name(),
		ArchiveURL: c.root.Repository + "/releases/download/" + url.PathEscape(c.root.Tag) + "/" + EnvelopeName}
	defer func() {
		if resultErr != nil {
			result.Close()
		}
	}()

	hash := sha256.New()
	written, err := io.CopyN(io.MultiWriter(file, hash), body, c.artifact.ArchiveSize)
	if err == nil {
		extra, readErr := io.CopyN(io.Discard, body, 1)
		if extra != 0 {
			err = errors.New("asset exceeds the size in the release manifest")
		} else if readErr != io.EOF {
			err = readErr
		}
	}
	closeErr := file.Close()
	if err != nil || written != c.artifact.ArchiveSize || hex.EncodeToString(hash.Sum(nil)) != c.artifact.ArchiveSHA256 {
		return nil, fmt.Errorf("asset %q does not match the size or SHA-256 in the attested release manifest", c.artifact.Asset)
	}
	if closeErr != nil {
		return nil, closeErr
	}
	zipped, err := zip.OpenReader(result.ArchivePath)
	if err != nil {
		return nil, err
	}
	defer zipped.Close()
	result.Package, result.ConfigSchema, err = readPackage(&zipped.Reader, c.artifact)
	if err != nil {
		return nil, err
	}
	result.Scan, err = c.scan(ctx, session)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (c candidate) scan(ctx context.Context, session session) (*vt.VTReport, error) {
	return fedrelease.PublishedScan(c.root, c.artifact, func(name string, limit int64) ([]byte, error) {
		data, err := session.bytes(ctx, c.release, name, limit)
		if errors.Is(err, errNotFound) {
			err = fs.ErrNotExist
		}
		return data, err
	})
}

func readPackage(zipped *zip.Reader, artifact manifest.ReleaseArtifact) (manifest.PackageManifest, []byte, error) {
	var empty manifest.PackageManifest
	if err := archive.ValidateEntries(zipped); err != nil {
		return empty, nil, err
	}
	data, err := readMetadataEntry(zipped, artifact.ManifestPath, artifact.PackageManifestSize, artifact.PackageManifestSHA256)
	if err != nil {
		return empty, nil, fmt.Errorf("embedded package manifest: %w", err)
	}
	pkg, err := manifest.ParsePackage(data)
	if err != nil {
		return empty, nil, err
	}
	canonical, err := manifest.CanonicalPackage(pkg)
	if err != nil {
		return empty, nil, err
	}
	if !bytes.Equal(canonical, data) || pkg.ID != artifact.PackageID || pkg.Version != artifact.Version {
		return empty, nil, errors.New("embedded package manifest is noncanonical or has mismatched identity")
	}
	if artifact.ConfigSchema == nil && pkg.Config.Schema == "" {
		return pkg, nil, nil
	}
	schema := artifact.ConfigSchema
	if schema == nil || schema.Asset != pkg.Config.Schema || schema.SHA256 != pkg.Config.SchemaSHA256 {
		return empty, nil, errors.New("package manifest and release root must bind the same embedded config schema")
	}
	schemaBytes, err := readMetadataEntry(zipped, schema.Asset, schema.Size, schema.SHA256)
	if err != nil {
		return empty, nil, fmt.Errorf("embedded config schema: %w", err)
	}
	return pkg, schemaBytes, nil
}

func readMetadataEntry(zipped *zip.Reader, path string, size int64, digest string) ([]byte, error) {
	if size <= 0 || size > maxMetadata {
		return nil, errors.New("ZIP entry size is outside metadata size limit")
	}
	body, err := zipped.Open(path)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := readLimited(body, size)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != size || manifest.SHA256(data) != digest {
		return nil, errors.New("ZIP entry does not match the size or SHA-256 in the release manifest")
	}
	return data, nil
}

type attestedRoot struct {
	root    manifest.ReleaseRoot
	payload []byte
	signer  attest.Signer
}

// readAttestedRoot reads the release manifest from an open envelope and verifies
// the attestation of the manifest and of every package in it.
func (c *Client) readAttestedRoot(ctx context.Context, session session, repository string, release release) (attestedRoot, error) {
	result, err := c.attestedRoot(ctx, session, repository, "", release)
	if err != nil {
		return attestedRoot{}, fmt.Errorf("GitHub release %q: %w", release.Tag, err)
	}
	return result, nil
}

func (c *Client) attestedRoot(ctx context.Context, session session, repository, repositoryID string, release release) (attestedRoot, error) {
	var none attestedRoot
	if release.Tag == "" || release.Draft {
		return none, errors.New("missing a published tag")
	}
	payload, err := session.bytes(ctx, release, manifestAsset, maxMetadata)
	if err != nil {
		return none, err
	}
	bundle, err := session.bytes(ctx, release, fedrelease.AttestationName, maxAttestation)
	if errors.Is(err, fs.ErrNotExist) {
		return none, ErrNoAttestation
	}
	if err != nil {
		return none, fmt.Errorf("read %s: %w", fedrelease.AttestationName, err)
	}
	root, err := manifest.ParseRelease(payload)
	if err != nil {
		return none, err
	}
	signer, err := c.verifyAttestation(ctx, bundle, repository, repositoryID, root, payload)
	if err != nil {
		return none, err
	}
	if root.Tag != release.Tag {
		return none, fmt.Errorf("%w: its release manifest names the tag %q", ErrOtherRelease, root.Tag)
	}
	canonical, err := manifest.CanonicalRelease(root)
	if err != nil {
		return none, err
	}
	if !bytes.Equal(canonical, payload) {
		return none, errors.New("release manifest is not canonical")
	}
	if tagVersion := versionFromTag(root.Tag); tagVersion != nil && tagVersion.Original() != root.Release {
		return none, fmt.Errorf("its release manifest has the version %q", root.Release)
	}
	return attestedRoot{root, payload, signer}, nil
}

// ErrNoAttestation refuses a release that nobody attested.
var ErrNoAttestation = errors.New("no GitHub attestation (" + fedrelease.AttestationName + "), so nothing proves who built it. " +
	"Only releases made by the Federation release workflow in a public repository are accepted")

// verifyAttestation checks that the release workflow of Federation attested the
// manifest and all its packages for the repository.
func (c *Client) verifyAttestation(ctx context.Context, bundle []byte, repository, repositoryID string, root manifest.ReleaseRoot, payload []byte) (attest.Signer, error) {
	if c.Trust == nil {
		return attest.Signer{}, errors.New("no trusted root to verify attestations with")
	}
	subject := attest.Subject{Repository: repository, RepositoryID: repositoryID, ManifestRepository: root.Repository, ManifestSHA256: manifest.SHA256(payload)}
	for _, artifact := range root.Artifacts {
		subject.PackageSHA256 = append(subject.PackageSHA256, artifact.ArchiveSHA256)
	}
	return c.Trust.Verify(ctx, bundle, subject)
}
