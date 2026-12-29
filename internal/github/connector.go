package github

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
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
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

type Client struct {
	HTTPClient  *http.Client
	APIBaseURL  string
	Credentials credentialStore
	Keyring     *signing.Keyring
}

type Resolved struct {
	Root         manifest.ReleaseRoot
	Artifact     manifest.ReleaseArtifact
	Package      manifest.PackageManifest
	RootSHA256   string
	ArchivePath  string
	ArchiveURL   string
	ConfigSchema []byte
	Warnings     []string
	// Attestation is the unverified Sigstore bundle of the release, or nil.
	Attestation []byte
	// Scan is the conclusive VirusTotal report in the signed release, or nil.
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
			if !r.publishedPackageRelease() || !r.hasSignedFiles() {
				continue
			}
			candidate, err := c.readCandidates(ctx, session, source, r)
			if errors.Is(err, resolver.ErrPackageNotFound) {
				continue
			}
			var historical *retiredRelease
			if errors.As(err, &historical) {
				// Another release may carry the package under a current key.
				break
			}
			if err != nil {
				return nil, err
			}
			return candidate[0].fetch(ctx, session)
		}
	}
	var candidates []candidate
	var retired []*retiredRelease
	const pageSize = 100
	for page := 1; ; page++ {
		var releases []release
		err := session.json(ctx, fmt.Sprintf("/releases?per_page=%d&page=%d", pageSize, page), &releases)
		if err != nil {
			return nil, err
		}
		for _, release := range releases {
			if !release.publishedPackageRelease() || !release.hasSignedFiles() || (!exact && release.Prerelease) {
				continue
			}
			item, err := c.readCandidates(ctx, session, source, release)
			if errors.Is(err, resolver.ErrPackageNotFound) {
				continue
			}
			var historical *retiredRelease
			if errors.As(err, &historical) {
				retired = append(retired, historical)
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("GitHub release %q: %w", release.Tag, err)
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
		for _, historical := range retired {
			if artifacts, _ := historical.carried(source); len(artifacts) != 0 {
				return nil, fmt.Errorf("no release signed with a current key matches %q; re-publish the package under a current key: %w", source.Selector, historical)
			}
		}
		return nil, fmt.Errorf("no signed release matches %q: %w", source.Selector, resolver.ErrPackageNotFound)
	}
	if exact {
		if err := interchangeable(source.Selector, candidates); err != nil {
			return nil, err
		}
		for _, historical := range retired {
			if err := historical.agreesWith(source, candidates[0]); err != nil {
				return nil, err
			}
		}
	}
	var result *Resolved
	if source.Selector == resolver.LatestCompatible {
		result, err = fetchCompatible(ctx, session, candidates, target)
	} else {
		result, err = candidates[0].fetch(ctx, session)
	}
	if err != nil {
		return nil, err
	}
	for _, historical := range retired {
		if !exact && !historical.superseded(source, candidates, result.Artifact) {
			result.Close()
			return nil, historical
		}
		result.Warnings = append(result.Warnings, "Skipped GitHub "+historical.Error())
	}
	sort.Strings(result.Warnings)
	return result, nil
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
// The caller compares the result with the pin. Only the REST API can read the
// CI artifact of a commit and, with a token, a private repository.
//
// Unlike ResolveTag, it does not ask which commit the tag names now: the pinned
// digest of the signed release manifest already fixes the commit and all files.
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
	// The locked URL tells the one-asset layout from separate release files.
	r := release{Tag: pin.Release}
	if strings.HasSuffix(pin.URL, "/"+EnvelopeName) {
		r.Assets = []asset{{Name: EnvelopeName}}
	}
	resolved, err := c.fetchRelease(ctx, api.downloads(), parsed, r)
	if errors.Is(err, errNotFound) && api.token != "" {
		return c.ResolveTag(ctx, source, pin.Release)
	}
	return resolved, err
}

// fetchRelease verifies one release and its selected package, downloading a
// Federation envelope once for both.
func (c *Client) fetchRelease(ctx context.Context, session session, source resolver.SourceSelector, r release) (*Resolved, error) {
	if r.hasEnvelope() {
		var cleanup func()
		var err error
		session, cleanup, err = session.releaseEnvelope(ctx, r)
		if err != nil {
			return nil, err
		}
		defer cleanup()
	}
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
	if err := c.Keyring.Validate(); err != nil {
		return session{}, source, err
	}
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

func (r release) publishedPackageRelease() bool {
	if r.Draft {
		return false
	}
	if strings.HasPrefix(r.Tag, federationPrefix) {
		return true
	}
	for _, asset := range r.Assets {
		if asset.Name == signatureAsset || asset.Name == EnvelopeName {
			return true
		}
	}
	return false
}

func (c *Client) readCandidates(ctx context.Context, session session, source resolver.SourceSelector, release release) ([]candidate, error) {
	if session.bundle == nil && release.hasEnvelope() {
		var cleanup func()
		var err error
		session, cleanup, err = session.releaseEnvelope(ctx, release)
		if err != nil {
			return nil, err
		}
		defer cleanup()
	}
	signed, err := c.readSignedRoot(ctx, session, source.RepositoryURL, release)
	if err != nil {
		return nil, err
	}
	if release.hasEnvelope() && !session.direct {
		var commit struct {
			SHA string `json:"sha"`
		}
		if err := session.json(ctx, "/commits/"+url.PathEscape("refs/tags/"+release.Tag), &commit); err != nil {
			return nil, fmt.Errorf("resolve GitHub tag commit: %w", err)
		}
		if !strings.EqualFold(signed.root.Commit, commit.SHA) {
			return nil, errors.New("signed release commit differs from GitHub tag")
		}
	}
	root, rootBytes := signed.root, signed.payload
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
	rootHash := manifest.SHA256(rootBytes)
	if errors.Is(err, resolver.ErrAmbiguousPackage) {
		return []candidate{{
			release: release, root: root, rootHash: rootHash, selectionError: err,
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
		results = append(results, candidate{release: release, root: root, rootHash: rootHash, artifact: artifact})
	}
	if len(results) == 0 {
		return nil, resolver.ErrPackageNotFound
	}
	return results, nil
}

// A retired release is authentic under its historical key, but outside the
// current trust policy. Retain its identity so discovery can rule out rollback.
type retiredRelease struct {
	root   manifest.ReleaseRoot
	reason error
}

func (r *retiredRelease) Error() string {
	return fmt.Sprintf("release %q: %v", r.root.Tag, r.reason)
}

func (r *retiredRelease) Unwrap() error { return r.reason }

func versionFromTag(tag string) *semver.Version {
	version, _ := semver.StrictNewVersion(strings.TrimPrefix(strings.TrimPrefix(tag, federationPrefix), "v"))
	return version
}

// carried returns the artifacts matching source. Without a package path, a
// release of several packages returns all of them with ErrAmbiguousPackage.
func (r *retiredRelease) carried(source resolver.SourceSelector) ([]manifest.ReleaseArtifact, error) {
	artifacts, err := resolver.SelectSourceArtifacts(r.root, source)
	if errors.Is(err, resolver.ErrPackageNotFound) {
		return nil, nil
	}
	if errors.Is(err, resolver.ErrAmbiguousPackage) {
		return r.root.Artifacts, err
	}
	return artifacts, err
}

// agreesWith rejects a retired release that carries the exact requested version
// with other bytes than the validly signed candidate.
func (r *retiredRelease) agreesWith(source resolver.SourceSelector, selected candidate) error {
	artifacts, err := r.carried(source)
	if err != nil {
		return fmt.Errorf("GitHub release %q: %w", r.root.Tag, err)
	}
	for _, artifact := range artifacts {
		if identityOf(artifact) != identityOf(selected.artifact) {
			return fmt.Errorf("exact package version %q in %q has different contents than in a release that is no longer trusted: %w",
				source.Selector, selected.root.Tag, r)
		}
	}
	return nil
}

// superseded reports whether skipping the retired release cannot hide a newer
// package. Each package it carries must be older than the selected one, or be
// signed with identical bytes by a current key, in a newer product release.
func (r *retiredRelease) superseded(source resolver.SourceSelector, candidates []candidate, selected manifest.ReleaseArtifact) bool {
	release := versionFromTag(r.root.Tag)
	if release == nil {
		return false
	}
	artifacts, _ := r.carried(source)
	if len(artifacts) == 0 {
		return release.LessThan(newestCarrier(candidates, selected))
	}
	selectedVersion, _ := semver.StrictNewVersion(selected.Version)
	for _, artifact := range artifacts {
		if carrier := newestCarrier(candidates, artifact); carrier != nil && release.LessThan(carrier) {
			continue
		}
		version, _ := semver.StrictNewVersion(artifact.Version)
		if !version.LessThan(selectedVersion) || !release.LessThan(newestCarrier(candidates, selected)) {
			return false
		}
	}
	return true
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
	if session.bundle == nil && c.release.hasEnvelope() {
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
	result := &Resolved{Root: c.root, Artifact: c.artifact, RootSHA256: c.rootHash, ArchivePath: file.Name(),
		ArchiveURL: c.root.Repository + "/releases/download/" + url.PathEscape(c.root.Tag) + "/" + url.PathEscape(c.artifact.Asset)}
	if c.release.hasEnvelope() {
		result.ArchiveURL = c.root.Repository + "/releases/download/" + url.PathEscape(c.root.Tag) + "/" + EnvelopeName
	}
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
			err = errors.New("asset exceeds signed size")
		} else if readErr != io.EOF {
			err = readErr
		}
	}
	closeErr := file.Close()
	if err != nil || written != c.artifact.ArchiveSize || hex.EncodeToString(hash.Sum(nil)) != c.artifact.ArchiveSHA256 {
		return nil, fmt.Errorf("asset %q does not match signed size or SHA-256", c.artifact.Asset)
	}
	if closeErr != nil {
		return nil, closeErr
	}
	result.Package, result.ConfigSchema, err = readPackage(result.ArchivePath, c.artifact)
	if err != nil {
		return nil, err
	}
	result.Scan, err = fedrelease.SignedScan(c.root, c.artifact, func(name string, limit int64) ([]byte, error) {
		data, err := session.bytes(ctx, c.release, name, limit)
		if errors.Is(err, errNotFound) {
			err = fs.ErrNotExist
		}
		return data, err
	})
	if err != nil {
		return nil, err
	}
	// Only the envelope carries an attestation. Asking for it among separate
	// release files would cost a request for each release without one.
	if session.bundle != nil {
		result.Attestation, err = session.bytes(ctx, c.release, fedrelease.AttestationName, maxAttestation)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("read %s: %w", fedrelease.AttestationName, err)
		}
	}
	return result, nil
}

func readPackage(filename string, artifact manifest.ReleaseArtifact) (manifest.PackageManifest, []byte, error) {
	var empty manifest.PackageManifest
	zipped, err := zip.OpenReader(filename)
	if err != nil {
		return empty, nil, err
	}
	defer zipped.Close()
	if err := archive.ValidateEntries(&zipped.Reader); err != nil {
		return empty, nil, err
	}
	data, err := readMetadataEntry(&zipped.Reader, artifact.ManifestPath, artifact.PackageManifestSize, artifact.PackageManifestSHA256)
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
	schemaBytes, err := readMetadataEntry(&zipped.Reader, schema.Asset, schema.Size, schema.SHA256)
	if err != nil {
		return empty, nil, fmt.Errorf("embedded config schema: %w", err)
	}
	return pkg, schemaBytes, nil
}

func readMetadataEntry(zipped *zip.Reader, path string, size int64, digest string) ([]byte, error) {
	if size <= 0 || size > maxMetadata {
		return nil, errors.New("signed ZIP entry size is outside metadata size limit")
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
		return nil, errors.New("ZIP entry does not match signed size or SHA-256")
	}
	return data, nil
}

type signedRoot struct {
	root               manifest.ReleaseRoot
	payload, signature []byte
}

func (c *Client) readSignedRoot(ctx context.Context, session session, repository string, release release) (signedRoot, error) {
	if release.Tag == "" || release.Draft {
		return signedRoot{}, errors.New("GitHub release is missing a published tag")
	}
	rootBytes, err := session.bytes(ctx, release, manifestAsset, maxMetadata)
	if err != nil {
		return signedRoot{}, err
	}
	signature, err := session.bytes(ctx, release, signatureAsset, ed25519.SignatureSize)
	if err != nil {
		return signedRoot{}, err
	}
	root, err := manifest.ParseRelease(rootBytes)
	if err != nil {
		return signedRoot{}, err
	}
	if root.Signature == nil || root.Signature.Algorithm != "ed25519" {
		return signedRoot{}, errors.New("release root requires Ed25519 signature metadata")
	}
	if !strings.EqualFold(root.Repository, repository) || root.Tag != release.Tag {
		return signedRoot{}, errors.New("release root repository or tag does not match GitHub source")
	}
	canonical, err := manifest.CanonicalRelease(root)
	if err != nil {
		return signedRoot{}, err
	}
	if !bytes.Equal(canonical, rootBytes) {
		return signedRoot{}, errors.New("signed release root is not canonical")
	}
	if tagVersion := versionFromTag(root.Tag); tagVersion != nil && tagVersion.Original() != root.Release {
		return signedRoot{}, errors.New("signed release version does not match release tag")
	}
	if err := c.Keyring.Verify(repository, root.Signature.KeyID, root.Signature.PolicyRevision, rootBytes, signature); err != nil {
		if errors.Is(err, signing.ErrRevokedKey) || errors.Is(err, signing.ErrExpiredKey) {
			return signedRoot{}, &retiredRelease{root: root, reason: err}
		}
		return signedRoot{}, err
	}
	return signedRoot{root, rootBytes, signature}, nil
}
