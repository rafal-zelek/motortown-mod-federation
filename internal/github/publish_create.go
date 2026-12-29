package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

type publishRelease struct {
	ID         int64  `json:"id"`
	Tag        string `json:"tag_name"`
	Commit     string `json:"target_commitish"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	UploadURL  string `json:"upload_url"`
	Assets     []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"assets"`
}

type publishStatusError int

func (e publishStatusError) Error() string { return fmt.Sprintf("GitHub HTTP %d", e) }

func (a *publishAPI) releaseForPublish(ctx context.Context, root manifest.ReleaseRoot, sum string, create bool, beforeWrite func() error) (publishRelease, error) {
	var release publishRelease
	err := a.getJSON(ctx, "/releases/tags/"+url.PathEscape(root.Tag), &release)
	if errors.Is(err, publishStatusError(http.StatusNotFound)) && create {
		release, err = a.findOrCreateDraft(ctx, root, sum, beforeWrite)
	}
	if err != nil {
		return release, fmt.Errorf("find GitHub Release %s: %w", root.Tag, err)
	}
	if release.ID <= 0 || release.Tag != root.Tag {
		return release, fmt.Errorf("GitHub returned an unexpected release for %s", root.Tag)
	}
	if release.Draft {
		if !create {
			return release, fmt.Errorf("GitHub Release %s must already exist and be published", root.Tag)
		}
		if err := checkDraft(release, root, sum); err != nil {
			return release, err
		}
	}
	_, err = a.checkTag(ctx, root, release.Draft)
	return release, err
}

func draftMarker(root manifest.ReleaseRoot, digest string) string {
	return fmt.Sprintf("MotorTown Federation release from %s at commit %s. Envelope SHA-256 %s.", root.Repository, root.Commit, digest)
}

func isPrerelease(root manifest.ReleaseRoot) bool {
	version, err := semver.StrictNewVersion(root.Release)
	return err == nil && version.Prerelease() != ""
}

func checkDraft(release publishRelease, root manifest.ReleaseRoot, sum string) error {
	if release.ID <= 0 || release.Tag != root.Tag || !release.Draft ||
		release.Body != draftMarker(root, sum) || !strings.EqualFold(release.Commit, root.Commit) ||
		release.Prerelease != isPrerelease(root) {
		return fmt.Errorf("GitHub Release %s has a conflicting draft; resolve it before retrying", root.Tag)
	}
	for _, asset := range release.Assets {
		if asset.Name != EnvelopeName {
			return fmt.Errorf("GitHub draft %s has an unrelated asset %q", root.Tag, asset.Name)
		}
	}
	if len(release.Assets) > 1 {
		return fmt.Errorf("GitHub draft %s has duplicate Federation assets", root.Tag)
	}
	return nil
}

func (a *publishAPI) findOrCreateDraft(ctx context.Context, root manifest.ReleaseRoot, sum string, beforeWrite func() error) (publishRelease, error) {
	var match publishRelease
	for page := 1; ; page++ {
		var releases []publishRelease
		if err := a.getJSON(ctx, fmt.Sprintf("/releases?per_page=100&page=%d", page), &releases); err != nil {
			return match, err
		}
		for _, release := range releases {
			if release.Tag != root.Tag {
				continue
			}
			if match.ID != 0 {
				return match, fmt.Errorf("multiple GitHub releases match tag %s", root.Tag)
			}
			match = release
		}
		if len(releases) < 100 {
			break
		}
	}
	if match.ID != 0 {
		return match, nil
	}
	if err := beforeWrite(); err != nil {
		return match, err
	}
	tagExists, err := a.checkTag(ctx, root, true)
	if err != nil {
		return match, err
	}
	if !tagExists {
		var commit struct {
			SHA string `json:"sha"`
		}
		if err := a.getJSON(ctx, "/commits/"+root.Commit, &commit); err != nil {
			return match, fmt.Errorf("resolve source commit before creating a draft: %w", err)
		}
		if !strings.EqualFold(commit.SHA, root.Commit) {
			return match, errors.New("GitHub did not confirm the source commit")
		}
	}
	params := map[string]any{
		"tag_name": root.Tag, "target_commitish": root.Commit, "name": root.Tag, "body": draftMarker(root, sum),
		"draft": true, "prerelease": isPrerelease(root), "make_latest": "false",
	}
	if err := a.writeJSON(ctx, http.MethodPost, "/releases", params, &match, http.StatusCreated); err != nil {
		return match, fmt.Errorf("create draft %s; retry with the same bundle: %w", root.Tag, err)
	}
	return match, checkDraft(match, root, sum)
}

func (a *publishAPI) checkTag(ctx context.Context, root manifest.ReleaseRoot, allowAbsent bool) (bool, error) {
	var commit struct {
		SHA string `json:"sha"`
	}
	err := a.getJSON(ctx, "/commits/"+url.PathEscape("refs/tags/"+root.Tag), &commit)
	// GitHub answers 422 "No commit found for SHA", not 404, for a ref that does not exist.
	if allowAbsent && (errors.Is(err, publishStatusError(http.StatusNotFound)) || errors.Is(err, publishStatusError(http.StatusUnprocessableEntity))) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("resolve GitHub tag %s: %w", root.Tag, err)
	}
	if !strings.EqualFold(commit.SHA, root.Commit) {
		return true, fmt.Errorf("GitHub tag %s resolves to %s, the release manifest names %s; refusing to publish", root.Tag, commit.SHA, root.Commit)
	}
	return true, nil
}

func (a *publishAPI) finalizeDraft(ctx context.Context, release publishRelease, root manifest.ReleaseRoot, sum, notes string) error {
	endpoint := fmt.Sprintf("/releases/%d", release.ID)
	var current publishRelease
	if err := a.getJSON(ctx, endpoint, &current); err != nil {
		return fmt.Errorf("reload draft %s: %w", root.Tag, err)
	}
	if current.ID != release.ID {
		return fmt.Errorf("GitHub returned an unexpected draft ID for %s", root.Tag)
	}
	if err := checkDraft(current, root, sum); err != nil {
		return err
	}
	found, err := a.matchEnvelope(ctx, current, sum)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("verified envelope is missing from draft %s; retry with the same bundle", root.Tag)
	}
	tagExists, err := a.checkTag(ctx, root, true)
	if err != nil {
		return err
	}
	if !tagExists {
		params := map[string]string{"ref": "refs/tags/" + root.Tag, "sha": root.Commit}
		if err := a.writeJSON(ctx, http.MethodPost, "/git/refs", params, nil, http.StatusCreated); err != nil {
			return fmt.Errorf("create tag %s; retry with the same bundle: %w", root.Tag, err)
		}
	}
	if _, err := a.checkTag(ctx, root, false); err != nil {
		return err
	}
	latest := "legacy"
	if current.Prerelease || a.neverLatest {
		latest = "false"
	}
	params := map[string]any{"draft": false, "make_latest": latest, "body": current.Body + "\n\n" + notes}
	if err := a.writeJSON(ctx, http.MethodPatch, endpoint, params, &current, http.StatusOK); err != nil {
		return fmt.Errorf("publish draft %s; retry with the same bundle: %w", root.Tag, err)
	}
	if current.ID != release.ID || current.Tag != root.Tag || current.Draft {
		return fmt.Errorf("GitHub did not confirm publication of draft %s", root.Tag)
	}
	return nil
}

// scanNotes states the VirusTotal result of every package.
func scanNotes(directory string, root manifest.ReleaseRoot) (string, error) {
	var lines []string
	for _, artifact := range root.Artifacts {
		report, err := fedrelease.PublishedScan(root, artifact, func(name string, _ int64) ([]byte, error) {
			return os.ReadFile(filepath.Join(directory, name))
		})
		if err != nil {
			return "", err
		}
		line := "Not scanned by VirusTotal"
		if report != nil {
			line = report.Summary()
		}
		if len(root.Artifacts) > 1 {
			line = fmt.Sprintf("- %s %s: %s", artifact.PackageID, artifact.Version, line)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}

// addNotes appends the scan result to the notes of a published release, which
// belong to the author, unless it is already there. With neverLatest it also
// tells GitHub not to make that release the latest one.
func (a *publishAPI) addNotes(ctx context.Context, release publishRelease, notes string) error {
	endpoint := fmt.Sprintf("/releases/%d", release.ID)
	var current publishRelease
	err := a.getJSON(ctx, endpoint, &current)
	if err == nil && (current.ID != release.ID || current.Tag != release.Tag) {
		err = errors.New("GitHub returned an unexpected release")
	}
	if err == nil {
		// GitHub may store the notes with CRLF line ends.
		params := map[string]any{}
		body := strings.ReplaceAll(current.Body, "\r\n", "\n")
		if !strings.Contains("\n"+body+"\n", "\n"+notes+"\n") {
			if body = strings.TrimRight(body, "\n "); body != "" {
				body += "\n\n"
			}
			params["body"] = body + notes
		}
		if a.neverLatest {
			params["make_latest"] = "false"
		}
		if len(params) == 0 {
			return nil
		}
		err = a.writeJSON(ctx, http.MethodPatch, endpoint, params, &current, http.StatusOK)
	}
	if err != nil {
		return fmt.Errorf("the package is published, but the notes or latest setting of release %s could not be updated; run publish again: %w", release.Tag, err)
	}
	return nil
}

func (a *publishAPI) writeJSON(ctx context.Context, method, endpoint string, payload, response any, expected int) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+"/repos/"+a.repo+endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != expected {
		return publishStatusError(resp.StatusCode)
	}
	if response == nil {
		return nil
	}
	data, err = readLimited(resp.Body, maxMetadata)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, response)
}
