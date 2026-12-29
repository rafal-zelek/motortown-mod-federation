package github

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// FetchBaseline materializes a verified previous release in a new directory.
// No published predecessor is a successful result with no output directory.
func (c *Client) FetchBaseline(ctx context.Context, repository, prefix, version, output string) (string, error) {
	want, err := semver.StrictNewVersion(version)
	if err != nil {
		return "", fmt.Errorf("baseline requires an exact SemVer candidate, got %q", version)
	}
	if err := manifest.ValidateReleaseTag(prefix + version); err != nil {
		return "", err
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("baseline destination already exists: %s", output)
	}
	s, source, err := c.sourceSession(resolver.SourceSelector{RepositoryURL: repository, Selector: version})
	if err != nil {
		return "", err
	}
	r, err := s.previousRelease(ctx, prefix, want)
	if err != nil || r.Tag == "" {
		return "", err
	}
	if r.hasEnvelope() {
		var cleanup func()
		s, cleanup, err = s.releaseEnvelope(ctx, r)
		if err != nil {
			return "", fmt.Errorf("baseline %s: %w", r.Tag, err)
		}
		defer cleanup()
	}
	signed, err := c.readSignedRoot(ctx, s, source.RepositoryURL, r)
	if err != nil {
		return "", fmt.Errorf("baseline %s: %w", r.Tag, err)
	}
	if signed.root.Release != strings.TrimPrefix(r.Tag, prefix) {
		return "", fmt.Errorf("signed baseline version differs from tag %q", r.Tag)
	}
	var commit struct{ SHA string }
	if err := s.json(ctx, "/commits/"+url.PathEscape("refs/tags/"+r.Tag), &commit); err != nil {
		return "", fmt.Errorf("resolve baseline tag commit: %w", err)
	}
	if signed.root.Commit != commit.SHA {
		return "", fmt.Errorf("signed baseline commit differs from GitHub tag %q", r.Tag)
	}
	staging, err := os.MkdirTemp(filepath.Dir(output), ".mtmod-baseline-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	if err := s.stageBaseline(ctx, r, signed, staging); err != nil {
		return "", fmt.Errorf("baseline %s: %w", r.Tag, err)
	}
	if _, err := fedrelease.Verify(filepath.Join(staging, fedrelease.RootName), c.Keyring); err != nil {
		return "", fmt.Errorf("baseline %s: %w", r.Tag, err)
	}
	if err := os.Rename(staging, output); err != nil {
		return "", err
	}
	return r.Tag, nil
}

func (s session) previousRelease(ctx context.Context, prefix string, want *semver.Version) (release, error) {
	const pageSize = 100
	var previous release
	var best *semver.Version
	for page := 1; ; page++ {
		var releases []release
		err := s.json(ctx, fmt.Sprintf("/releases?per_page=%d&page=%d", pageSize, page), &releases)
		if err != nil {
			return release{}, fmt.Errorf("read published release history: %w", err)
		}
		if releases == nil {
			return release{}, errors.New("invalid GitHub release history")
		}
		for _, r := range releases {
			if r.Tag == "" {
				return release{}, errors.New("missing GitHub release tag in release history")
			}
			raw, matches := strings.CutPrefix(r.Tag, prefix)
			if r.Draft || r.Prerelease || !matches {
				continue
			}
			version, err := semver.StrictNewVersion(raw)
			if err != nil || version.Prerelease() != "" || version.Metadata() != "" {
				continue
			}
			core, err := semver.StrictNewVersion(fmt.Sprintf("%d.%d.%d", want.Major(), want.Minor(), want.Patch()))
			if err != nil {
				return release{}, err
			}
			if version.GreaterThan(core) || want.Prerelease() != "" && version.Equal(core) {
				return release{}, fmt.Errorf("candidate %s predates published release %s", want, r.Tag)
			}
			if version.LessThan(core) && r.publishedPackageRelease() && (best == nil || version.GreaterThan(best)) {
				previous, best = r, version
			}
		}
		if len(releases) < pageSize {
			return previous, nil
		}
	}
}

func (s session) stageBaseline(ctx context.Context, r release, signed signedRoot, directory string) error {
	if err := os.WriteFile(filepath.Join(directory, manifestAsset), signed.payload, 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, signatureAsset), signed.signature, 0600); err != nil {
		return err
	}
	for _, name := range []string{fedrelease.RegistryName, fedrelease.ChecksumsName} {
		data, err := s.bytes(ctx, r, name, maxMetadata)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(directory, name), data, 0600); err != nil {
			return err
		}
	}
	// The root was authenticated and parsed before reading these names and sizes.
	for _, asset := range fedrelease.BoundAssets(signed.root) {
		if err := s.stageAsset(ctx, r, directory, asset); err != nil {
			return err
		}
	}
	return nil
}

func (s session) stageAsset(ctx context.Context, r release, directory string, asset manifest.ReleaseAsset) error {
	body, err := s.download(ctx, r, asset.Asset)
	if err != nil {
		return err
	}
	defer body.Close()
	file, err := os.OpenFile(filepath.Join(directory, asset.Asset), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(file, io.LimitReader(body, asset.Size+1))
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if n != asset.Size {
		return fmt.Errorf("%s differs from signed asset size", asset.Asset)
	}
	return nil
}

// FetchPackageBaseline discovers a predecessor by its signed package version,
// independently of the product release tag that carries it.
func (c *Client) FetchPackageBaseline(ctx context.Context, repository, version, packageID, packagePath, output string) (string, error) {
	want, err := semver.StrictNewVersion(version)
	if err != nil {
		return "", fmt.Errorf("invalid candidate version: %w", err)
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("baseline destination already exists: %s", output)
	}
	s, source, err := c.sourceSession(resolver.SourceSelector{RepositoryURL: repository, Selector: version})
	if err != nil {
		return "", err
	}
	found, err := c.selectPackageBaselines(ctx, s, source.RepositoryURL, []packageQuery{{id: packageID, path: packagePath, version: want}})
	if err != nil || found[0].release.Tag == "" {
		return "", err
	}
	if err := c.stagePackageBaseline(ctx, s, source.RepositoryURL, found[0], output); err != nil {
		return "", err
	}
	return found[0].release.Tag, nil
}

type packageQuery struct {
	id, path string
	version  *semver.Version
	// publishing is the signed artifact about to be published. It matches the
	// package by ID at any path, ignores product tag naming, and additionally
	// rejects different bytes under an already published package version.
	publishing *manifest.ReleaseArtifact
}

type packageBaseline struct {
	release release
	version *semver.Version
	path    string
	asset   string
	pkg     string
	root    [32]byte
}

// selectPackageBaselines walks the whole published history once and returns,
// for each query, the newest stable predecessor (zero value if there is none).
func (c *Client) selectPackageBaselines(ctx context.Context, s session, repository string, queries []packageQuery) ([]packageBaseline, error) {
	publishing := len(queries) > 0 && queries[0].publishing != nil
	found := make([]packageBaseline, len(queries))
	for page := 1; ; page++ {
		var releases []release
		if err := s.json(ctx, fmt.Sprintf("/releases?per_page=100&page=%d", page), &releases); err != nil {
			return nil, fmt.Errorf("read published release history: %w", err)
		}
		if releases == nil {
			return nil, errors.New("invalid GitHub release history")
		}
		for _, r := range releases {
			// GitHub's prerelease flag is not signed, so it never decides the channel.
			if r.Draft || !r.publishedPackageRelease() {
				continue
			}
			product := versionFromTag(r.Tag)
			if !publishing && (product == nil || product.Prerelease() != "") {
				continue
			}
			rs := s
			cleanup := func() {}
			var err error
			if r.hasEnvelope() {
				rs, cleanup, err = s.releaseEnvelope(ctx, r)
				if err != nil {
					return nil, fmt.Errorf("baseline %s: %w", r.Tag, err)
				}
			}
			signed, readErr := c.readSignedRoot(ctx, rs, repository, r)
			cleanup()
			if readErr != nil {
				return nil, fmt.Errorf("baseline %s: %w", r.Tag, readErr)
			}
			if signed.root.Tag != r.Tag || !publishing && signed.root.Release != product.String() {
				return nil, fmt.Errorf("signed baseline identity differs from tag %q", r.Tag)
			}
			if publishing {
				product, err = semver.StrictNewVersion(signed.root.Release)
				if err != nil {
					return nil, fmt.Errorf("baseline %s: %w", r.Tag, err)
				}
			}
			stable := product.Prerelease() == ""
			for i, q := range queries {
				for _, a := range signed.root.Artifacts {
					if a.PackageID != q.id || !publishing && a.PackagePath != q.path {
						continue
					}
					v, err := semver.StrictNewVersion(a.Version)
					if err != nil {
						return nil, err
					}
					if publishing && v.Equal(q.version) && (a.ArchiveSHA256 != q.publishing.ArchiveSHA256 || a.PackageManifestSHA256 != q.publishing.PackageManifestSHA256) {
						return nil, fmt.Errorf("package %s version %s is already published in %s with different bytes; bump the package version", q.id, v, r.Tag)
					}
					if !stable || v.Prerelease() != "" {
						continue
					}
					want := q.version
					core, _ := semver.StrictNewVersion(fmt.Sprintf("%d.%d.%d", want.Major(), want.Minor(), want.Patch()))
					if v.GreaterThan(core) || want.Prerelease() != "" && v.Equal(core) {
						return nil, fmt.Errorf("candidate package %s predates published stable package %s in %s; bump [mod].version", want, v, r.Tag)
					}
					best := &found[i]
					if best.version == nil || v.GreaterThan(best.version) {
						*best = packageBaseline{release: r, version: v, path: a.PackagePath, asset: a.ArchiveSHA256, pkg: a.PackageManifestSHA256, root: sha256.Sum256(signed.payload)}
					} else if v.Equal(best.version) && (a.ArchiveSHA256 != best.asset || a.PackageManifestSHA256 != best.pkg) {
						return nil, fmt.Errorf("published package %s has conflicting bytes for version %s", q.id, v)
					}
				}
			}
		}
		if len(releases) < 100 {
			return found, nil
		}
	}
}

// stagePackageBaseline materializes and verifies a selected predecessor in a
// new directory.
func (c *Client) stagePackageBaseline(ctx context.Context, s session, repository string, selected packageBaseline, output string) error {
	r := selected.release
	rs := s
	cleanup := func() {}
	if r.hasEnvelope() {
		var err error
		rs, cleanup, err = s.releaseEnvelope(ctx, r)
		if err != nil {
			return err
		}
	}
	defer cleanup()
	signed, err := c.readSignedRoot(ctx, rs, repository, r)
	if err != nil {
		return err
	}
	if sha256.Sum256(signed.payload) != selected.root {
		return fmt.Errorf("signed baseline %s changed during discovery; retry", r.Tag)
	}
	var commit struct{ SHA string }
	if err := s.json(ctx, "/commits/"+url.PathEscape("refs/tags/"+r.Tag), &commit); err != nil {
		return err
	}
	if signed.root.Commit != commit.SHA {
		return fmt.Errorf("signed baseline commit differs from GitHub tag %q", r.Tag)
	}
	staging, err := os.MkdirTemp(filepath.Dir(output), ".mtmod-baseline-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := rs.stageBaseline(ctx, r, signed, staging); err != nil {
		return err
	}
	if _, err := fedrelease.Verify(filepath.Join(staging, fedrelease.RootName), c.Keyring); err != nil {
		return err
	}
	return os.Rename(staging, output)
}
