package github

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

const (
	maxEnvelopeSize    int64 = 1 << 30
	maxEnvelopeEntries       = 10000
)

// openEnvelope keeps package bytes on disk; all inner reads remain bounded by
// the attested metadata and package archive verification paths.
func openEnvelope(body io.Reader) (*os.File, *zip.Reader, error) {
	f, err := os.CreateTemp("", "mtpm-envelope-*.zip")
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*os.File, *zip.Reader, error) { f.Close(); os.Remove(f.Name()); return nil, nil, err }
	n, err := io.Copy(f, io.LimitReader(body, maxEnvelopeSize+1))
	if err != nil {
		return fail(err)
	}
	if n > maxEnvelopeSize {
		return fail(errors.New("GitHub artifact envelope exceeds size limit"))
	}
	z, err := zip.NewReader(f, n)
	if err != nil {
		return fail(err)
	}
	if err := archive.ValidateEntries(z); err != nil {
		return fail(err)
	}
	if len(z.File) > maxEnvelopeEntries {
		return fail(errors.New("GitHub artifact envelope has too many entries"))
	}
	return f, z, nil
}

func isSnapshot(r release) bool {
	return strings.HasPrefix(r.Tag, "ci-") && resolver.IsCommit(strings.TrimPrefix(r.Tag, "ci-"))
}

func (c *Client) resolveSnapshot(ctx context.Context, s session, source resolver.SourceSelector) (*Resolved, error) {
	name := "mtmod-federation-" + source.Selector
	var selected int64
	for page := 1; ; page++ {
		var response struct {
			Artifacts []struct {
				ID          int64  `json:"id"`
				Name        string `json:"name"`
				Expired     bool   `json:"expired"`
				WorkflowRun struct {
					HeadSHA string `json:"head_sha"`
				} `json:"workflow_run"`
			} `json:"artifacts"`
		}
		if err := s.json(ctx, "/actions/artifacts?name="+url.QueryEscape(name)+"&per_page=100&page="+strconv.Itoa(page), &response); err != nil {
			return nil, err
		}
		for _, a := range response.Artifacts {
			if a.Name != name || a.WorkflowRun.HeadSHA != source.Selector {
				continue
			}
			if a.Expired {
				continue
			}
			if a.ID <= 0 {
				return nil, errors.New("invalid GitHub CI artifact ID")
			}
			if selected != 0 {
				return nil, errors.New("multiple CI artifacts match this commit; remove ambiguous artifacts or publish a durable release")
			}
			selected = a.ID
		}
		if len(response.Artifacts) < 100 {
			break
		}
	}
	if selected == 0 {
		return nil, errors.New("attested CI artifact unavailable or expired: ensure the commit's workflow run on the default branch uploaded " + name + "; publish a durable release before retention expires")
	}
	body, err := s.get(ctx, "/actions/artifacts/"+strconv.FormatInt(selected, 10)+"/zip", "application/vnd.github+json", true)
	if err != nil {
		return nil, fmt.Errorf("CI artifact download unavailable (artifact may have expired or access may require MOTORTOWN_GITHUB_TOKEN with Actions read permission): %w", err)
	}
	defer body.Close()
	file, bundle, err := openEnvelope(body)
	if err != nil {
		return nil, err
	}
	defer func() { file.Close(); os.Remove(file.Name()) }()
	s.bundle = bundle
	r := release{Tag: "ci-" + source.Selector}
	items, err := c.readCandidates(ctx, s, source, r)
	if err != nil {
		return nil, err
	}
	if len(items) != 1 {
		return nil, errors.New("CI artifact must select exactly one package")
	}
	if items[0].root.Commit != source.Selector {
		return nil, errors.New("attested CI manifest commit differs from requested SHA")
	}
	result, err := items[0].fetch(ctx, s)
	if err != nil {
		return nil, err
	}
	result.ArchiveURL = fmt.Sprintf("%s/actions/artifacts/%d", source.RepositoryURL, selected)
	return result, nil
}
