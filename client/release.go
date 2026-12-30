package client

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/runtimevendor"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
	"github.com/rafal-zelek/motortown-mod-federation/runtime"
)

// BuildOrigin says what the attestation covers of a mod's binaries.
type BuildOrigin string

// PackagedOnly: the attested workflow packed, scanned and published files that
// another job of the author handed over. It did not compile them, so nothing
// proves which source code they come from. Every release accepted today is like
// this.
const PackagedOnly BuildOrigin = "packaged-only"

// Provenance is what the verified attestation of a release says.
type Provenance struct {
	// Repository is the "owner/name" that published the release, and
	// RepositoryID its permanent number on GitHub.
	Repository   string `json:"repository"`
	RepositoryID string `json:"repositoryId"`
	// Workflow is the path of the workflow that signed, such as
	// "owner/name/.github/workflows/file.yml", WorkflowRef the Git ref it came
	// from and WorkflowCommit its commit.
	Workflow       string `json:"workflow"`
	WorkflowRef    string `json:"workflowRef"`
	WorkflowCommit string `json:"workflowCommit"`
	// SourceCommit is the author's commit that the release names.
	SourceCommit string      `json:"sourceCommit"`
	Binaries     BuildOrigin `json:"binaries"`
}

type ScanState string

const (
	ScanClean   ScanState = "clean"
	ScanFlagged ScanState = "flagged"
	ScanNone    ScanState = "none"
)

// Scan is the VirusTotal result that the author's workflow attached. Link leads
// to VirusTotal itself.
type Scan struct {
	State    ScanState `json:"state"`
	Findings []Finding `json:"findings,omitempty"`
	// Engines is how many scanners gave a verdict, or 0 if it is not known.
	Engines   int       `json:"engines,omitempty"`
	ScannedAt time.Time `json:"scannedAt,omitzero"`
	Link      string    `json:"link"`
	// Fingerprint identifies the findings that nobody accepted yet.
	Fingerprint string `json:"fingerprint,omitempty"`
}

type Finding struct {
	Engine   string `json:"engine"`
	Result   string `json:"result"`
	Category string `json:"category"`
}

type Dependency struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// ReleaseInfo describes one mod of a verified release.
type ReleaseInfo struct {
	Mod        string     `json:"mod"`
	Version    string     `json:"version"`
	Tag        string     `json:"tag"`
	Provenance Provenance `json:"provenance"`
	Scan       Scan       `json:"scan"`
	// TestedBuilds are the author's tested versions of the game.
	TestedBuilds []string `json:"testedBuilds"`
	// TestedGames are the SHA-256 of the tested game programs.
	TestedGames []string `json:"testedGames"`
	// HasDLL means that it holds program code for Windows, such as a DLL, a plugin
	// or an EXE, and not only scripts and data. The names that files get in the game
	// folder count, and what is in them.
	HasDLL bool `json:"hasDll"`
	// UsesLoader means that it needs UE4SS.
	UsesLoader   bool         `json:"usesLoader"`
	Dependencies []Dependency `json:"dependencies,omitempty"`
	// Size and SHA256 are those of the mod's package inside the release.
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func releaseURL(repository, tag string) string {
	return "https://" + releaseHost + "/" + repository + "/releases/download/" + tag + "/" + github.EnvelopeName
}

// ReleaseInfo downloads a release, verifies its attestation and describes one
// mod in it. The download is kept, so that a following Apply does not repeat it.
//
// Kinds: InvalidLink, Offline, DownloadFailed, TooLarge, AttestationMissing,
// AttestationInvalid, CatalogMismatch, RepositoryChanged, Canceled, Failed.
func (c *Client) ReleaseInfo(ctx context.Context, repository, tag, id string) (*ReleaseInfo, error) {
	name, err := ParseRepository(repository)
	if err != nil {
		return nil, err
	}
	installed, err := c.service(c.dir).InspectDirect(c.profile())
	if err != nil {
		return nil, localError(err)
	}
	data, err := c.download(ctx, name, tag, maxRelease, nil)
	if err != nil {
		return nil, err
	}
	want := github.Wanted{Repository: "https://github.com/" + name, RepositoryID: knownID(installed, name, id), Tag: tag, PackageID: id}
	release, err := c.verify(ctx, data, want)
	if err != nil {
		return nil, err
	}
	scan, err := c.service(c.dir).Scan(ctx, installed.Project, commands.DirectPackage{Release: release})
	if err != nil {
		return nil, localError(err)
	}
	return describe(release, scan)
}

// knownID returns the GitHub ID that a repository had when a mod was first
// installed from it, or empty.
func knownID(installed commands.Installed, repository, id string) string {
	if entry, ok := installed.Locked(id); ok {
		return entry.SourceRepositoryID
	}
	// The game folder remembers it too, if Options.Dir was lost.
	if known := installed.Index.Repositories[id]; known != "" {
		return known
	}
	for _, entry := range installed.Lock.Packages {
		if resolver.RepositoryName(entry.Source) == strings.ToLower(repository) {
			return entry.SourceRepositoryID
		}
	}
	return ""
}

// download returns a release, from the cache if GitHub says it did not change
// or cannot be reached. Who published it is not known yet. Larger than limit is
// KindTooLarge.
func (c *Client) download(ctx context.Context, repository, tag string, limit int64, progress func(done, total int64)) ([]byte, error) {
	if manifest.ValidateReleaseTag(tag) != nil || strings.ContainsAny(tag, "/%?#") {
		return nil, &Error{Kind: KindInvalid, Err: errors.New("invalid release tag")}
	}
	address := releaseURL(repository, tag)
	saved, entry, ok := c.releases.load(address)
	large := ok && int64(len(saved)) > limit
	if large {
		// What the server has now may be smaller.
		saved, entry, ok = nil, cached{}, false
	}
	resp, err := c.fetch.get(ctx, address, limit, entry.ETag, progress)
	if errors.Is(err, errTooLarge) || large && KindOf(err) == KindOffline {
		return nil, &Error{Kind: KindTooLarge, Err: err}
	}
	if ok && KindOf(err) == KindOffline {
		return saved, nil
	}
	if err != nil {
		return nil, err
	}
	if resp.unchanged && ok {
		c.releases.touch(entry)
		if progress != nil {
			progress(int64(len(saved)), int64(len(saved)))
		}
		return saved, nil
	}
	c.releases.store(address, resp.etag, resp.data)
	return resp.data, nil
}

// verify checks the attestation of downloaded bytes and returns the package in
// them. A release that fails is deleted from the cache.
func (c *Client) verify(ctx context.Context, data []byte, want github.Wanted) (*github.Resolved, error) {
	want.Target = clientTarget("", "")
	c.trust.Lock()
	reader := github.Client{Trust: c.trust.use()}
	release, err := reader.ReadEnvelope(ctx, data, want)
	if errors.Is(err, attest.ErrRootUnavailable) {
		c.trust.opened = time.Time{}
	}
	c.trust.Unlock()
	if err == nil {
		return release, nil
	}
	if canceled := canceled(ctx); canceled != nil {
		return nil, canceled
	}
	var changed *attest.RepositoryChangedError
	var file *fs.PathError
	failure := &Error{Kind: KindAttestationInvalid, Err: err}
	switch {
	case errors.Is(err, github.ErrNoAttestation):
		failure.Kind = KindAttestationMissing
	case errors.As(err, &changed):
		failure.Kind = KindRepositoryChanged
	case errors.Is(err, github.ErrTooLarge):
		failure.Kind = KindTooLarge
	case errors.Is(err, github.ErrOtherRelease):
		failure.Kind = KindCatalogMismatch
	case errors.Is(err, attest.ErrRootUnavailable):
		return nil, &Error{Kind: KindOffline, Host: "tuf-repo-cdn.sigstore.dev", Err: err}
	case errors.As(err, &file) && !errors.Is(err, fs.ErrNotExist):
		return nil, &Error{Kind: KindFailed, Files: []string{file.Path}, Err: err}
	}
	failure.Blockers = []Blocker{{Kind: failure.Kind, Mod: want.PackageID, Version: want.Version}}
	c.releases.remove(releaseURL(strings.TrimPrefix(want.Repository, "https://github.com/"), want.Tag))
	return nil, failure
}

// clientTarget is the game client with the loader that this version installs.
func clientTarget(exe, build string) manifest.Target {
	return manifest.Target{
		Type: manifest.Client, Game: "MotorTown", GameBuild: build, ClientEXESHA256: exe, Platform: "windows-x86_64",
		Loader: "ue4ss", LoaderVersion: runtimevendor.Version, ModLoaderVersion: runtime.Version,
	}
}

func describe(release *github.Resolved, scan commands.ScanResult) (*ReleaseInfo, error) {
	pkg, signer := release.Package, release.Signer
	workflow, ref, _ := strings.Cut(signer.WorkflowRef, "@")
	info := &ReleaseInfo{
		Mod: pkg.ID, Version: pkg.Version, Tag: release.Root.Tag,
		Provenance: Provenance{
			Repository: strings.TrimPrefix(signer.Repository, "https://github.com/"), RepositoryID: signer.RepositoryID,
			Workflow: workflow, WorkflowRef: ref, WorkflowCommit: signer.WorkflowSHA, SourceCommit: release.Root.Commit, Binaries: PackagedOnly,
		},
		Scan: describeScan(release.Artifact.ArchiveSHA256, scan), TestedBuilds: pkg.TestedBuilds, TestedGames: pkg.TestedClientEXEs,
		UsesLoader: pkg.Engine.ModLoader != "", Size: release.Artifact.ArchiveSize, SHA256: release.Artifact.ArchiveSHA256,
	}
	for _, id := range slices.Sorted(maps.Keys(pkg.Dependencies)) {
		info.Dependencies = append(info.Dependencies, Dependency{id, pkg.Dependencies[id]})
	}
	zipped, err := zip.NewReader(bytes.NewReader(release.Archive), int64(len(release.Archive)))
	if err != nil {
		return nil, &Error{Kind: KindAttestationInvalid, Err: err}
	}
	if info.HasDLL, err = archive.HasNativeCode(zipped, pkg); err != nil {
		return nil, &Error{Kind: KindAttestationInvalid, Err: err}
	}
	return info, nil
}

func describeScan(sha string, scan commands.ScanResult) Scan {
	result := Scan{State: ScanNone, Link: vt.Link(sha)}
	report := scan.Report()
	if report == nil {
		return result
	}
	result.State, result.Engines = ScanClean, report.Engines
	result.ScannedAt, _ = time.Parse(time.RFC3339, report.ReportTimestamp)
	for _, finding := range scan.Findings() {
		result.State = ScanFlagged
		result.Findings = append(result.Findings, Finding{plain(finding.Engine), plain(finding.Result), plain(finding.Category)})
	}
	if open := scan.Fingerprints(); len(open) > 0 {
		result.Fingerprint = security.Combined(open)
	}
	return result
}
