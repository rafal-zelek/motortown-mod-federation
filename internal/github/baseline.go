package github

import (
	"context"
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
	if err != nil || want.Prerelease() != "" || want.Metadata() != "" {
		return "", fmt.Errorf("baseline requires an exact major.minor.patch candidate, got %q", version)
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
			if version.GreaterThan(want) {
				return release{}, fmt.Errorf("candidate %s predates published release %s", want, r.Tag)
			}
			if version.LessThan(want) && (best == nil || version.GreaterThan(best)) {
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
