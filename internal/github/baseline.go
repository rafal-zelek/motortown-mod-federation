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
	var selected release
	var best *semver.Version
	var bestAsset, bestManifest string
	var bestRoot [32]byte
	for page := 1; ; page++ {
		var releases []release
		if err := s.json(ctx, fmt.Sprintf("/releases?per_page=100&page=%d", page), &releases); err != nil {
			return "", fmt.Errorf("read published release history: %w", err)
		}
		if releases == nil {
			return "", errors.New("invalid GitHub release history")
		}
		for _, r := range releases {
			if r.Draft || r.Prerelease || !r.publishedPackageRelease() {
				continue
			}
			product := versionFromTag(r.Tag)
			if product == nil || product.Prerelease() != "" {
				continue
			}
			rs := s
			cleanup := func() {}
			if r.hasEnvelope() {
				rs, cleanup, err = s.releaseEnvelope(ctx, r)
				if err != nil {
					return "", fmt.Errorf("baseline %s: %w", r.Tag, err)
				}
			}
			signed, readErr := c.readSignedRoot(ctx, rs, source.RepositoryURL, r)
			cleanup()
			if readErr != nil {
				return "", fmt.Errorf("baseline %s: %w", r.Tag, readErr)
			}
			if signed.root.Tag != r.Tag || signed.root.Release != product.String() {
				return "", fmt.Errorf("signed baseline identity differs from tag %q", r.Tag)
			}
			for _, a := range signed.root.Artifacts {
				if a.PackageID != packageID || a.PackagePath != packagePath {
					continue
				}
				v, err := semver.StrictNewVersion(a.Version)
				if err != nil {
					return "", err
				}
				if v.Prerelease() != "" {
					continue
				}
				core, _ := semver.StrictNewVersion(fmt.Sprintf("%d.%d.%d", want.Major(), want.Minor(), want.Patch()))
				if v.GreaterThan(core) || want.Prerelease() != "" && v.Equal(core) {
					return "", fmt.Errorf("candidate package %s predates published stable package %s in %s; bump [mod].version", version, v, r.Tag)
				}
				if best == nil || v.GreaterThan(best) {
					selected, best, bestAsset, bestManifest = r, v, a.ArchiveSHA256, a.PackageManifestSHA256
					bestRoot = sha256.Sum256(signed.payload)
				} else if v.Equal(best) && (a.ArchiveSHA256 != bestAsset || a.PackageManifestSHA256 != bestManifest) {
					return "", fmt.Errorf("published package %s has conflicting bytes for version %s", packageID, v)
				}
			}
		}
		if len(releases) < 100 {
			break
		}
	}
	if selected.Tag == "" {
		return "", nil
	}
	rs := s
	cleanup := func() {}
	if selected.hasEnvelope() {
		rs, cleanup, err = s.releaseEnvelope(ctx, selected)
		if err != nil {
			return "", err
		}
	}
	defer cleanup()
	signed, err := c.readSignedRoot(ctx, rs, source.RepositoryURL, selected)
	if err != nil {
		return "", err
	}
	if sha256.Sum256(signed.payload) != bestRoot {
		return "", fmt.Errorf("signed baseline %s changed during discovery; retry", selected.Tag)
	}
	var commit struct{ SHA string }
	if err := s.json(ctx, "/commits/"+url.PathEscape("refs/tags/"+selected.Tag), &commit); err != nil {
		return "", err
	}
	if signed.root.Commit != commit.SHA {
		return "", fmt.Errorf("signed baseline commit differs from GitHub tag %q", selected.Tag)
	}
	staging, err := os.MkdirTemp(filepath.Dir(output), ".mtmod-baseline-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	if err := rs.stageBaseline(ctx, selected, signed, staging); err != nil {
		return "", err
	}
	if _, err := fedrelease.Verify(filepath.Join(staging, fedrelease.RootName), c.Keyring); err != nil {
		return "", err
	}
	if err := os.Rename(staging, output); err != nil {
		return "", err
	}
	return selected.Tag, nil
}
