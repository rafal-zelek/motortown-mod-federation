package github

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// FetchRelease materializes an exact, signed Federation release from the one
// envelope on a shared product release. The destination must not exist.
func (c *Client) FetchRelease(ctx context.Context, repository, tag, output string) (fedrelease.Verified, error) {
	var zero fedrelease.Verified
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return zero, err
		}
		return zero, fmt.Errorf("candidate destination already exists: %s", output)
	}
	s, source, err := c.sourceSession(resolver.SourceSelector{RepositoryURL: repository, Selector: resolver.Latest})
	if err != nil {
		return zero, err
	}
	r, err := s.tag(ctx, tag)
	if err != nil {
		return zero, fmt.Errorf("candidate release %s: %w", tag, err)
	}
	if r.Prerelease == false {
		return zero, fmt.Errorf("candidate release %s is not marked prerelease", tag)
	}
	if !r.hasEnvelope() {
		return zero, fmt.Errorf("candidate release %s lacks %s", tag, EnvelopeName)
	}
	s, cleanup, err := s.releaseEnvelope(ctx, r)
	if err != nil {
		return zero, err
	}
	defer cleanup()
	signed, err := c.readSignedRoot(ctx, s, source.RepositoryURL, r)
	if err != nil {
		return zero, err
	}
	var commit struct {
		SHA string `json:"sha"`
	}
	if err := s.json(ctx, "/commits/"+url.PathEscape("refs/tags/"+tag), &commit); err != nil {
		return zero, err
	}
	if !strings.EqualFold(signed.root.Commit, commit.SHA) {
		return zero, errors.New("signed candidate commit differs from GitHub tag")
	}
	staging, err := os.MkdirTemp(filepath.Dir(output), ".mtmod-candidate-*")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(staging)
	if err := s.stageBaseline(ctx, r, signed, staging); err != nil {
		return zero, err
	}
	verified, err := fedrelease.Verify(filepath.Join(staging, fedrelease.RootName), c.Keyring)
	if err != nil {
		return zero, err
	}
	if err := os.Rename(staging, output); err != nil {
		return zero, err
	}
	return verified, nil
}
