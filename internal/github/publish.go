package github

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// EnvelopeName is the single Federation asset on a shared Companion release.
const EnvelopeName = "mtmod-federation.zip"

type PublishResult struct {
	Status string
	Tag    string
	SHA256 string
}

// Publish verifies the local files and their attestation, then adds a single immutable asset to
// an existing published GitHub Release. It never replaces or deletes assets.
func (c *Client) Publish(ctx context.Context, directory string) (PublishResult, error) {
	return c.publish(ctx, directory, false)
}

// PublishCreatingRelease also allows creation of a standalone GitHub Release.
func (c *Client) PublishCreatingRelease(ctx context.Context, directory string) (PublishResult, error) {
	return c.publish(ctx, directory, true)
}

func (c *Client) publish(ctx context.Context, directory string, create bool) (PublishResult, error) {
	verified, err := c.verifyForPublish(ctx, directory)
	if err != nil {
		return PublishResult{}, fmt.Errorf("verify release before publishing: %w", err)
	}
	root := verified.Root
	if strings.HasPrefix(root.Tag, "ci-") {
		return PublishResult{}, errors.New("CI snapshots are distributed as CI artifacts")
	}
	if root.Repository == "" || root.Tag == "" || len(root.Commit) != 40 {
		return PublishResult{}, errors.New("release lacks repository, tag or full commit")
	}
	for _, char := range root.Commit {
		if !strings.ContainsRune("0123456789abcdefABCDEF", char) {
			return PublishResult{}, errors.New("release has an invalid commit SHA")
		}
	}
	file, sum, err := createEnvelope(directory, root)
	if err != nil {
		return PublishResult{}, err
	}
	defer os.Remove(file)
	api, err := newPublishAPI(c, root.Repository)
	if err != nil {
		return PublishResult{}, err
	}
	// Runs at most once, and always before the first write to GitHub. Only an
	// identical, already published envelope skips it. An upload is followed by
	// one more check.
	history := sync.OnceValue(func() error {
		if err := c.checkPublishedHistory(ctx, api.token, verified, ""); err != nil {
			return fmt.Errorf("refusing to publish: compare with previous releases: %w", err)
		}
		return nil
	})
	release, err := api.releaseForPublish(ctx, root, sum, create, history)
	if err != nil {
		return PublishResult{}, err
	}
	exists, err := api.matchEnvelope(ctx, release, sum)
	if err != nil {
		return PublishResult{}, err
	}
	notes, err := scanNotes(directory, root)
	if err != nil {
		return PublishResult{}, err
	}
	if exists && !release.Draft {
		// A run that failed after the upload may have left the notes out.
		if err := api.addNotes(ctx, release, notes); err != nil {
			return PublishResult{}, err
		}
		return PublishResult{Status: "already-published", Tag: root.Tag, SHA256: sum}, nil
	}
	if err := history(); err != nil {
		return PublishResult{}, err
	}
	if !exists {
		if err := api.uploadEnvelope(ctx, release, file); err != nil {
			return PublishResult{}, err
		}
		// Another release may have been published since the first check. Assets
		// are never deleted here, so the error names what is left on GitHub.
		if err := c.checkPublishedHistory(ctx, api.token, verified, root.Tag); err != nil {
			state := fmt.Sprintf("%s is already attached to the published release %s; delete that asset before retrying", EnvelopeName, root.Tag)
			if release.Draft {
				state = fmt.Sprintf("draft %s is left unpublished with its envelope; retry with the same bundle, or delete the draft before publishing another one", root.Tag)
			}
			return PublishResult{}, fmt.Errorf("published history check after upload: %w (%s)", err, state)
		}
	}
	if release.Draft {
		if err := api.finalizeDraft(ctx, release, root, sum, notes); err != nil {
			return PublishResult{}, err
		}
	} else if err := api.addNotes(ctx, release, notes); err != nil {
		return PublishResult{}, err
	}
	return PublishResult{Status: "published", Tag: root.Tag, SHA256: sum}, nil
}

// verifyForPublish checks the files of a release directory and that GitHub
// attested them for the repository they name.
func (c *Client) verifyForPublish(ctx context.Context, directory string) (fedrelease.Verified, error) {
	verified, err := fedrelease.Verify(filepath.Join(directory, fedrelease.RootName))
	if err != nil {
		return verified, err
	}
	name := filepath.Join(directory, fedrelease.AttestationName)
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return verified, ErrNoAttestation
	}
	if err != nil {
		return verified, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxAttestation {
		return verified, fmt.Errorf("%s is not a regular file of at most %d bytes", fedrelease.AttestationName, maxAttestation)
	}
	bundle, err := os.ReadFile(name)
	if err != nil {
		return verified, err
	}
	payload, err := manifest.CanonicalRelease(verified.Root)
	if err != nil {
		return verified, err
	}
	_, err = c.verifyAttestation(ctx, bundle, verified.Root.Repository, "", verified.Root, payload)
	return verified, err
}

// checkPublishedHistory enforces for every package what bundle --previous-release
// enforces, since a bundle may have been built without it. After an upload,
// ownTag excludes the release that now carries the candidate itself.
func (c *Client) checkPublishedHistory(ctx context.Context, token string, candidate fedrelease.Verified, ownTag string) error {
	queries := make([]packageQuery, len(candidate.Root.Artifacts))
	for i := range candidate.Root.Artifacts {
		artifact := &candidate.Root.Artifacts[i]
		version, err := semver.StrictNewVersion(artifact.Version)
		if err != nil {
			return fmt.Errorf("package %s: %w", artifact.PackageID, err)
		}
		queries[i] = packageQuery{id: artifact.PackageID, path: artifact.PackagePath, version: version, publishing: artifact}
	}
	s, source, err := c.sourceSession(resolver.SourceSelector{RepositoryURL: candidate.Root.Repository, Selector: candidate.Root.Release})
	if err != nil {
		return err
	}
	// Read history with the publishing credential, which has a higher request limit.
	s.token = token
	found, err := c.selectPackageBaselines(ctx, s, source.RepositoryURL, queries, ownTag)
	if err != nil {
		return err
	}
	workspace, err := os.MkdirTemp("", ".mtmod-publish-history-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workspace)
	staged := make(map[string]fedrelease.Verified)
	for i, baseline := range found {
		tag := baseline.release.Tag
		if tag == "" {
			continue
		}
		previous, ok := staged[tag]
		if !ok {
			directory := filepath.Join(workspace, fmt.Sprint(len(staged)))
			if err := c.stagePackageBaseline(ctx, s, source.RepositoryURL, baseline, directory); err != nil {
				return fmt.Errorf("baseline %s: %w", tag, err)
			}
			previous, err = fedrelease.Verify(filepath.Join(directory, fedrelease.RootName))
			if err != nil {
				return fmt.Errorf("baseline %s: %w", tag, err)
			}
			staged[tag] = previous
		}
		for j, artifact := range previous.Root.Artifacts {
			if artifact.PackageID != queries[i].id || artifact.PackagePath != baseline.path {
				continue
			}
			if _, err := compatibility.CompareContract(previous.Packages[j], candidate.Packages[i]); err != nil {
				return fmt.Errorf("package %s against %s: %w", queries[i].id, tag, err)
			}
		}
	}
	return nil
}

func (a *publishAPI) matchEnvelope(ctx context.Context, release publishRelease, sum string) (bool, error) {
	for _, asset := range release.Assets {
		if asset.Name != EnvelopeName {
			continue
		}
		if asset.ID <= 0 {
			return false, errors.New("existing Federation asset has an invalid ID")
		}
		body, err := a.get(ctx, "/releases/assets/"+fmt.Sprint(asset.ID), "application/octet-stream")
		if err != nil {
			return false, fmt.Errorf("compare existing Federation asset: %w", err)
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, body)
		closeErr := body.Close()
		if err := errors.Join(copyErr, closeErr); err != nil {
			return false, err
		}
		if hex.EncodeToString(h.Sum(nil)) != sum {
			return false, fmt.Errorf("%s already exists with different bytes; use a new release/tag or resolve the conflict manually", EnvelopeName)
		}
		return true, nil
	}
	return false, nil
}

func (a *publishAPI) uploadEnvelope(ctx context.Context, release publishRelease, file string) error {
	upload, err := a.uploadURL(release.UploadURL, release.ID)
	if err != nil {
		return err
	}
	input, err := os.Open(file)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, upload, input)
	if err != nil {
		return err
	}
	request.ContentLength = info.Size()
	request.Header.Set("Authorization", "Bearer "+a.token)
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	request.Header.Set("Content-Type", "application/zip")
	response, err := a.client.Do(request)
	if err != nil {
		return fmt.Errorf("upload Federation asset: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return fmt.Errorf("upload Federation asset: GitHub HTTP %d; inspect %s on release %s before retrying", response.StatusCode, EnvelopeName, release.Tag)
	}
	return nil
}

type publishAPI struct {
	client            *http.Client
	base, repo, token string
	origin            *url.URL
	neverLatest       bool
}

func newPublishAPI(c *Client, repository string) (*publishAPI, error) {
	if !strings.HasPrefix(repository, "https://github.com/") || len(strings.Split(strings.TrimPrefix(repository, "https://github.com/"), "/")) != 2 {
		return nil, errors.New("release repository must be a GitHub owner/repo URL")
	}
	token := os.Getenv("GH_TOKEN")
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("publish requires GH_TOKEN with contents:write access")
	}
	base := strings.TrimRight(c.APIBaseURL, "/")
	if base == "" {
		base = "https://api.github.com"
	}
	origin, err := url.Parse(base)
	if err != nil || origin.Host == "" || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" || (origin.Scheme != "https" && !(origin.Scheme == "http" && loopback(origin.Hostname()))) {
		return nil, errors.New("invalid GitHub API origin")
	}
	if !loopback(origin.Hostname()) && origin.Host != "api.github.com" {
		return nil, errors.New("publish credentials require api.github.com")
	}
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	copyClient := *client
	copyClient.Jar = nil
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("GitHub publish API redirect refused") }
	return &publishAPI{client: &copyClient, base: base, repo: strings.TrimPrefix(repository, "https://github.com/"), token: token, origin: origin, neverLatest: c.NeverLatest}, nil
}

func (a *publishAPI) get(ctx context.Context, endpoint, accept string) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+"/repos/"+a.repo+endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+a.token)
	request.Header.Set("Accept", accept)
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	client := *a.client
	if accept == "application/octet-stream" {
		client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			if len(via) >= 10 || next.URL.User != nil {
				return errors.New("untrusted GitHub asset redirect")
			}
			host := strings.ToLower(next.URL.Hostname())
			storage := next.URL.Scheme == "https" && next.URL.Port() == "" && (host == "release-assets.githubusercontent.com" || host == "objects.githubusercontent.com" || host == "github-releases.githubusercontent.com")
			fixture := a.origin.Scheme == "http" && next.URL.Scheme == "http" && loopback(host)
			if !storage && !fixture {
				return errors.New("untrusted GitHub asset redirect")
			}
			next.Header.Del("Authorization")
			return nil
		}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, publishStatusError(response.StatusCode)
	}
	return response.Body, nil
}

func (a *publishAPI) getJSON(ctx context.Context, endpoint string, target any) error {
	body, err := a.get(ctx, endpoint, "application/vnd.github+json")
	if err != nil {
		return err
	}
	defer body.Close()
	data, err := readLimited(body, maxMetadata)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func (a *publishAPI) uploadURL(raw string, releaseID int64) (string, error) {
	raw = strings.SplitN(raw, "{", 2)[0]
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || !strings.HasPrefix(u.Path, "/repos/"+a.repo+"/releases/") || !strings.HasSuffix(u.Path, "/assets") {
		return "", errors.New("invalid GitHub release upload URL")
	}
	middle := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/repos/"+a.repo+"/releases/"), "/assets")
	if middle != fmt.Sprint(releaseID) {
		return "", errors.New("invalid GitHub release upload URL")
	}
	good := u.Scheme == "https" && u.Host == "uploads.github.com"
	fixture := a.origin.Scheme == "http" && u.Scheme == "http" && strings.EqualFold(u.Host, a.origin.Host)
	if !good && !fixture {
		return "", errors.New("untrusted GitHub release upload origin")
	}
	u.RawQuery = url.Values{"name": {EnvelopeName}}.Encode()
	return u.String(), nil
}

// The envelope lists exact verified files in sorted order with stable ZIP headers.
// The caller has verified the attestation, which no other file lists.
func createEnvelope(directory string, root manifest.ReleaseRoot) (string, string, error) {
	names := []string{fedrelease.RootName, fedrelease.AttestationName, fedrelease.RegistryName, fedrelease.ChecksumsName}
	for _, asset := range fedrelease.BoundAssets(root) {
		names = append(names, asset.Asset)
	}
	sort.Strings(names)
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if seen[strings.ToLower(name)] || filepath.Base(name) != name || name == "." || name == ".." {
			return "", "", fmt.Errorf("invalid duplicate envelope member %q", name)
		}
		seen[strings.ToLower(name)] = true
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", "", err
	}
	if len(entries) != len(names) {
		return "", "", errors.New("release directory has undeclared or missing files")
	}
	for _, entry := range entries {
		if !seen[strings.ToLower(entry.Name())] || !entry.Type().IsRegular() {
			return "", "", fmt.Errorf("undeclared or non-regular release file %q", entry.Name())
		}
	}
	output, err := os.CreateTemp("", ".mtmod-publish-*.zip")
	if err != nil {
		return "", "", err
	}
	path := output.Name()
	defer func() {
		output.Close()
		if err != nil {
			os.Remove(path)
		}
	}()
	writer := zip.NewWriter(output)
	for _, name := range names {
		input, openErr := os.Open(filepath.Join(directory, name))
		if openErr != nil {
			err = openErr
			break
		}
		info, statErr := input.Stat()
		if statErr != nil || !info.Mode().IsRegular() {
			input.Close()
			err = fmt.Errorf("release member %s is not regular: %v", name, statErr)
			break
		}
		header := &zip.FileHeader{Name: name, Method: zip.Store}
		header.SetModTime(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC))
		header.SetMode(0644)
		member, createErr := writer.CreateHeader(header)
		if createErr != nil {
			input.Close()
			err = createErr
			break
		}
		_, copyErr := io.Copy(member, input)
		closeErr := input.Close()
		if err = errors.Join(copyErr, closeErr); err != nil {
			break
		}
	}
	err = errors.Join(err, writer.Close())
	if err != nil {
		return "", "", err
	}
	if err = output.Close(); err != nil {
		return "", "", err
	}
	if info, statErr := os.Stat(path); statErr != nil || info.Size() > maxEnvelopeSize {
		os.Remove(path)
		if statErr != nil {
			return "", "", statErr
		}
		return "", "", errors.New("Federation envelope exceeds the reader's 1 GiB limit")
	}
	input, err := os.Open(path)
	if err != nil {
		os.Remove(path)
		return "", "", err
	}
	h := sha256.New()
	_, err = io.Copy(h, input)
	err = errors.Join(err, input.Close())
	if err != nil {
		os.Remove(path)
		return "", "", err
	}
	return path, hex.EncodeToString(h.Sum(nil)), nil
}
