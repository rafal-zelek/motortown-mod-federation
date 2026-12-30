package client

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/runtimevendor"
)

// Change asks for one exact version of a mod.
type Change struct {
	// Repository is "owner/name".
	Repository string `json:"repository"`
	// RepositoryID is the GitHub number that the repository had when the player
	// first installed from it, or empty. Keep Result.RepositoryID for it. For an
	// installed mod it is known without it.
	RepositoryID string `json:"repositoryId,omitempty"`
	Mod          string `json:"mod"`
	Version      string `json:"version"`
	Tag          string `json:"tag"`
	// GameBuild is the game version the launcher believes is installed, such as
	// 0.7.21-B1194, or empty. TestedBuilds are those of the catalog; they only
	// let Plan warn before the download. The release decides.
	GameBuild    string   `json:"gameBuild,omitempty"`
	TestedBuilds []string `json:"testedBuilds,omitempty"`
}

// Install returns the change that installs or updates to the current release of
// a mod in the catalog.
func (c *Catalog) Install(mod Mod) Change {
	return Change{Repository: c.Repository, Mod: mod.ID, Version: mod.Release.Version, Tag: mod.Release.Tag, TestedBuilds: mod.TestedBuilds}
}

type Action string

const (
	ActionInstall   Action = "install"
	ActionUpdate    Action = "update"
	ActionReinstall Action = "reinstall"
)

// Plan is what Apply would do, as far as it is known without a download.
type Plan struct {
	Root   string `json:"root"`
	Change Change `json:"change"`
	Action Action `json:"action"`
	// From is the installed version, or empty.
	From string `json:"from,omitempty"`
	// Blockers found so far. Apply finds those of the release itself.
	Blockers []Blocker `json:"blockers,omitempty"`
	// Untested means that the catalog does not name Change.GameBuild. It is only a
	// warning: which file it is about, and whether the release knows this game,
	// Apply finds out, and asks with KindUnknownBuild.
	Untested bool `json:"untested,omitempty"`
	// Packages are what will be installed, dependencies first. Plan knows only the
	// mod itself. If more comes with it, Apply stops with KindMorePackages, and
	// Confirm puts the full list here.
	Packages []PlannedPackage `json:"packages"`
	// GameSHA256 and State identify the game and the installed mods that this
	// plan is for. Apply refuses with KindStateChanged if they differ.
	GameSHA256 string `json:"gameSha256"`
	State      string `json:"state"`
}

// PlannedPackage is one mod to install and the repository that it comes from.
// Before the download, RepositoryID and SHA256 can be empty.
type PlannedPackage struct {
	ID           string `json:"id"`
	Version      string `json:"version"`
	Repository   string `json:"repository"`
	RepositoryID string `json:"repositoryId,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
}

// Confirm records that the player saw the packages of KindMorePackages. Apply
// then installs exactly these files. It returns false, and records nothing, for
// another blocker.
func (p *Plan) Confirm(b Blocker) bool {
	if b.Kind != KindMorePackages || len(b.Packages) == 0 {
		return false
	}
	p.Packages = slices.Clone(b.Packages)
	return true
}

// Plan checks a change against the game folder. It changes nothing and uses no
// network, so it can be called again while a dialog waits for the player.
// Reasons not to go on are in Plan.Blockers and are not errors.
//
// Kinds: InvalidLink, Invalid, NotGameFolder, Busy, Downgrade, Canceled, Failed.
func (c *Client) Plan(ctx context.Context, root string, change Change) (*Plan, error) {
	plan, _, err := c.plan(ctx, root, change)
	return plan, err
}

func (c *Client) plan(ctx context.Context, root string, change Change) (*Plan, *Status, error) {
	fail := func(err error) (*Plan, *Status, error) { return nil, nil, err }
	name, err := ParseRepository(change.Repository)
	if err != nil {
		return fail(err)
	}
	change.Repository = name
	version, err := semver.StrictNewVersion(change.Version)
	if err != nil || manifest.ValidatePackageID(change.Mod) != nil || manifest.ValidateReleaseTag(change.Tag) != nil {
		return fail(&Error{Kind: KindInvalid, Err: errors.New("the change names no valid mod, version or tag")})
	}
	if root, err = gameRoot(root); err != nil {
		return fail(err)
	}
	if err := checkGame(root); err != nil {
		return fail(err)
	}
	status, err := c.Status(ctx, root)
	if err != nil {
		return fail(err)
	}
	if status.Busy {
		return fail(&Error{Kind: KindBusy})
	}
	plan := &Plan{Root: root, Change: change, Action: ActionInstall, GameSHA256: status.GameSHA256, State: status.index.IndexSHA256, Blockers: status.folderBlockers()}
	known := knownID(status.index, name, change.Mod)
	plan.Packages = []PlannedPackage{{ID: change.Mod, Version: change.Version, Repository: name, RepositoryID: cmp.Or(known, change.RepositoryID)}}
	if len(status.ForeignFiles) > 0 {
		plan.Blockers = append(plan.Blockers, Blocker{Kind: KindForeignLoader, Files: status.ForeignFiles})
	}
	// Every install writes the loader's files again while a mod uses it.
	files := status.Loader.Files
	if mod, installed := status.Mod(change.Mod); installed {
		plan.Action, plan.From = ActionReinstall, mod.Version
		if old, err := semver.StrictNewVersion(mod.Version); err == nil {
			switch old.Compare(version) {
			case 1:
				return fail(&Error{Kind: KindDowngrade, Err: errors.New(mod.Version + " is installed")})
			case -1:
				plan.Action = ActionUpdate
			}
		}
		files = slices.Concat(mod.Files, files)
	}
	var modified []string
	for _, file := range files {
		if file.Kind == FileModified {
			modified = append(modified, file.Path)
		}
	}
	if len(modified) > 0 {
		plan.Blockers = append(plan.Blockers, Blocker{Kind: KindChangedFiles, Files: modified, Mod: change.Mod, Version: plan.From})
	}
	if known != "" && change.RepositoryID != "" && known != change.RepositoryID {
		plan.Blockers = append(plan.Blockers, Blocker{Kind: KindRepositoryChanged, Mod: change.Mod, Version: change.Version})
	}
	if change.GameBuild != "" && len(change.TestedBuilds) > 0 && !slices.Contains(change.TestedBuilds, change.GameBuild) {
		plan.Untested = true
	}
	return plan, status, nil
}

// Progress is the state of Apply. Done and Total are bytes of the download; a
// Total of 0 is not known yet, and it can grow when more files are needed.
type Progress struct {
	Step        Step
	Done, Total int64
}

// Result is a finished install.
type Result struct {
	Action        Action
	Mod           string
	From, Version string
	// Repository is the name in the release, which differs from the requested
	// one after a rename. Keep both this and RepositoryID.
	Repository, RepositoryID string
	Release                  *ReleaseInfo
	// Dependencies were installed with it.
	Dependencies []Dependency
	// Removed are old dependencies that nothing needs any more.
	Removed []string
	// LoaderInstalled means that UE4SS came with this mod.
	LoaderInstalled bool
	KeptFiles       []string
}

// Apply installs what the plan says in four steps: it checks the game folder
// again, downloads, verifies and installs. It does not rely on the plan being
// still true, and extracts the very bytes that it verified. Until StepInstall
// nothing in the game folder changes and ctx can cancel it; the install itself
// takes seconds, is not cancellable, and leaves either the old or the new state.
//
// If it stops, Error.Blockers says why. For those that are Waivable, ask the
// player, record it with Decisions.Accept and call Apply with the same plan. For
// KindMorePackages, show the list and record it with Plan.Confirm. The download
// is not repeated. progress may be nil. It is called from the calling
// goroutine and must return quickly.
func (c *Client) Apply(ctx context.Context, plan *Plan, decisions Decisions, progress func(Progress)) (*Result, error) {
	if progress == nil {
		progress = func(Progress) {}
	}
	if !c.changing.TryLock() {
		return nil, &Error{Kind: KindBusy, Step: StepCheck}
	}
	defer c.changing.Unlock()

	progress(Progress{Step: StepCheck})
	now, status, err := c.plan(ctx, plan.Root, plan.Change)
	if err != nil {
		return nil, at(StepCheck, err)
	}
	if err := blocked(StepCheck, now.Blockers); err != nil {
		return nil, err
	}
	if now.State != plan.State || now.GameSHA256 != plan.GameSHA256 {
		return nil, &Error{Kind: KindStateChanged, Step: StepCheck}
	}

	progress(Progress{Step: StepDownload})
	work := &installer{Client: c, plan: now, status: status, decisions: decisions, confirmed: plan.Packages, progress: progress, envelopes: make(map[string][]byte)}
	if err := work.downloadAll(ctx); err != nil {
		return nil, at(StepDownload, err)
	}

	progress(Progress{Step: StepVerify})
	packages, err := work.verifyAll(ctx)
	if err != nil {
		return nil, at(StepVerify, err)
	}
	if err := c.ensureProfile(); err != nil {
		return nil, at(StepVerify, localError(err))
	}
	service := c.service(now.Root)
	service.RuntimeFiles = work.runtime
	change := commands.DirectChange{Install: packages, Label: now.Change.Mod, Check: func() error { return c.unchanged(now.Root, now.GameSHA256, now.State) }}
	if err := service.PreviewDirect(ctx, c.profile(), change); err != nil {
		return nil, at(StepVerify, localError(err))
	}
	if err := canceled(ctx); err != nil {
		return nil, at(StepVerify, err)
	}

	progress(Progress{Step: StepInstall})
	done, err := service.ApplyDirect(context.WithoutCancel(ctx), c.profile(), change)
	if err != nil {
		return nil, at(StepInstall, c.installError(now.Root, err))
	}
	result := &Result{
		Action: now.Action, Mod: now.Change.Mod, From: now.From, Version: now.Change.Version, Release: work.info,
		Repository: work.info.Provenance.Repository, RepositoryID: work.info.Provenance.RepositoryID,
		Removed: done.Removed, KeptFiles: done.Kept, LoaderInstalled: !status.Loader.Installed && work.usesLoader,
	}
	for _, item := range packages {
		if !item.Wanted {
			result.Dependencies = append(result.Dependencies, Dependency{item.Release.Package.ID, item.Release.Package.Version})
		}
	}
	return result, nil
}

// unchanged runs right before the first write, under the installation lock.
func (c *Client) unchanged(root, game, state string) error {
	running, err := c.running()
	if err != nil {
		return err
	}
	if running {
		return blocked("", []Blocker{{Kind: KindGameRunning}})
	}
	// Hash the program itself, whatever its modification time says.
	digest, err := c.freshHash(root)
	if err != nil {
		return err
	}
	installed, err := c.service(root).InspectDirect(c.profile())
	if err != nil {
		return err
	}
	if digest != game || installed.IndexSHA256 != state {
		return &Error{Kind: KindStateChanged}
	}
	return nil
}

func (c *Client) freshHash(root string) (string, error) {
	var fresh exeCache
	return fresh.hash(root)
}

// installError tells an install that was undone from one that needs Repair.
func (c *Client) installError(root string, err error) error {
	if pending, checkErr := install.Interrupted(install.Target{Root: root}); checkErr == nil && pending != nil {
		return &Error{Kind: KindInterrupted, Blockers: []Blocker{{Kind: KindInterrupted, Mod: pending.Label}}, Err: err}
	}
	return localError(err)
}

// installer holds the downloads of one Apply.
type installer struct {
	*Client
	plan      *Plan
	status    *Status
	decisions Decisions
	confirmed []PlannedPackage
	progress  func(Progress)

	envelopes map[string][]byte // by URL
	needed    []neededPackage   // dependencies first
	done      int64             // bytes of finished downloads
	loader    string            // the UE4SS archive, if one is needed

	usesLoader bool
	info       *ReleaseInfo
}

type neededPackage struct {
	id, version, repository, tag string
}

func (w *installer) url(p neededPackage) string { return releaseURL(p.repository, p.tag) }

func (w *installer) fetchRelease(ctx context.Context, p neededPackage) ([]byte, error) {
	if data, ok := w.envelopes[w.url(p)]; ok {
		return data, nil
	}
	left := w.maxChange - w.done
	data, err := w.download(ctx, p.repository, p.tag, min(maxRelease, left), w.report)
	if KindOf(err) == KindTooLarge && left < maxRelease {
		err = &Error{Kind: KindTooLarge, Err: fmt.Errorf("the mod and what it depends on may have at most %d MB together", w.maxChange>>20)}
	}
	if err == nil {
		w.envelopes[w.url(p)] = data
		w.done += int64(len(data))
	}
	return data, err
}

func (w *installer) report(done, total int64) {
	if total > 0 {
		total += w.done
	}
	w.progress(Progress{StepDownload, w.done + done, total})
}

// downloadAll gets the release and, going by what it claims, the releases of
// missing dependencies and UE4SS. Nothing is trusted yet: verifyAll decides, and
// the engine refuses if something was left out.
func (w *installer) downloadAll(ctx context.Context) error {
	change := w.plan.Change
	seen := make(map[string]bool)
	loader := false
	var add func(neededPackage, []byte) error
	add = func(p neededPackage, data []byte) error {
		seen[p.id] = true
		if len(seen) > 64 {
			return &Error{Kind: KindInvalid, Err: errors.New("too many dependencies")}
		}
		// A release that cannot be read fails its verification with the reason.
		pkg, err := github.Peek(data, p.id, p.version)
		if err == nil {
			loader = loader || pkg.Engine.ModLoader != ""
			for _, id := range slices.Sorted(maps.Keys(pkg.Dependencies)) {
				version := pkg.Dependencies[id]
				repository, err := provider(p.repository, pkg.DependencySources[id])
				if err != nil {
					return err
				}
				if seen[id] || w.has(id, version, repository) {
					continue
				}
				dependency, data, err := w.locate(ctx, p, id, version, repository)
				if err != nil {
					return err
				}
				if err := add(dependency, data); err != nil {
					return err
				}
			}
		}
		w.needed = append(w.needed, p)
		return nil
	}
	first := neededPackage{change.Mod, change.Version, change.Repository, change.Tag}
	data, err := w.fetchRelease(ctx, first)
	if err != nil {
		return err
	}
	if err := add(first, data); err != nil {
		return err
	}
	// Installed mods may need the loader even if this one does not.
	if loader || w.status.Loader.Installed {
		return w.fetchLoader(ctx)
	}
	return nil
}

// has reports whether a dependency is installed from the repository that the
// other mod names. Under another name it may still be the same repository, which
// only its release can tell.
func (w *installer) has(id, version, repository string) bool {
	mod, ok := w.status.Mod(id)
	return ok && mod.Version == version && mod.State != FilesMissing && strings.EqualFold(mod.Repository, repository)
}

// provider returns the repository of a dependency: the source that the manifest
// names, or that of the mod itself.
func provider(parent, source string) (string, error) {
	if source == "" {
		return parent, nil
	}
	name := resolver.RepositoryName(strings.TrimSuffix(source, "/"))
	// A source can also name a package path behind the repository.
	if parts := strings.Split(name, "/"); len(parts) > 2 {
		name = parts[0] + "/" + parts[1]
	}
	repository, err := ParseRepository(name)
	if err != nil {
		return "", &Error{Kind: KindInvalid, Err: err}
	}
	return repository, nil
}

// locate finds the release of a dependency: the one that needs it, or a release
// of its repository under a usual tag for that version.
func (w *installer) locate(ctx context.Context, parent neededPackage, id, version, repository string) (neededPackage, []byte, error) {
	p := neededPackage{id, version, repository, parent.tag}
	if strings.EqualFold(p.repository, parent.repository) {
		data := w.envelopes[w.url(parent)]
		if _, err := github.Peek(data, id, version); err == nil {
			return p, data, nil
		}
	}
	var last error
	for _, prefix := range []string{"v", "federation-v", ""} {
		p.tag = prefix + version
		data, err := w.fetchRelease(ctx, p)
		var failed *Error
		if errors.As(err, &failed) && failed.HTTPStatus == 404 {
			last = err
			continue
		}
		if err != nil {
			return p, nil, err
		}
		if _, err := github.Peek(data, id, version); err == nil {
			return p, data, nil
		}
		last = &Error{Kind: KindCatalogMismatch, Blockers: []Blocker{{Kind: KindCatalogMismatch, Mod: id, Version: version}}}
	}
	return p, nil, last
}

// fetchLoader finds the archive of UE4SS unless the game folder has all of it.
func (w *installer) fetchLoader(ctx context.Context) error {
	if w.loaderReady(w.plan.Root) {
		return nil
	}
	if w.archive != "" {
		if runtimevendor.CheckArchive(w.archive) == nil {
			w.loader = w.archive
			return nil
		}
	}
	data, _, ok := w.releases.load(UE4SSURL)
	if !ok || digest(data) != UE4SSSHA256 {
		resp, err := w.fetch.get(ctx, UE4SSURL, runtimevendor.ArchiveSize, "", w.report)
		if err != nil {
			return err
		}
		if digest(resp.data) != UE4SSSHA256 {
			return &Error{Kind: KindDownloadFailed, Host: releaseHost, Err: errors.New("this is not the pinned UE4SS " + UE4SSVersion)}
		}
		data = resp.data
	}
	// The engine reads a file, and checks its hash again as it does.
	directory := filepath.Join(w.dir, "cache", "loader")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return localError(err)
	}
	w.loader = filepath.Join(directory, "ue4ss-"+UE4SSVersion+".zip")
	if err := replaceFile(w.loader, data); err != nil {
		return localError(err)
	}
	return nil
}

// runtime gives the engine the files of UE4SS.
func (w *installer) runtime(ctx context.Context, target, root, _ string) (map[string][]byte, error) {
	if w.loader == "" {
		return w.runtimeFiles(ctx, target, root, "")
	}
	// Without the root, an older UE4SS of ours does not stop its replacement.
	return w.runtimeFiles(ctx, target, "", w.loader)
}

// expected reports whether the player has seen a dependency: it was confirmed, or
// exactly these bytes are recorded already.
func (w *installer) expected(p PlannedPackage) bool {
	old, ok := w.status.index.Locked(p.ID)
	return slices.Contains(w.confirmed, p) || ok && old.SourceRepositoryID == p.RepositoryID && strings.EqualFold(old.SHA256, p.SHA256)
}

// checkProviders holds the dependencies that were found to the verified manifest:
// each comes from the repository that it names.
func (w *installer) checkProviders(p neededPackage, pkg manifest.PackageManifest) ([]Blocker, error) {
	var blockers []Blocker
	for _, id := range slices.Sorted(maps.Keys(pkg.Dependencies)) {
		repository, err := provider(p.repository, pkg.DependencySources[id])
		if err != nil {
			return nil, err
		}
		found := slices.ContainsFunc(w.needed, func(n neededPackage) bool { return n.id == id && strings.EqualFold(n.repository, repository) })
		if !found && !w.has(id, pkg.Dependencies[id], repository) {
			blockers = append(blockers, Blocker{Kind: KindModConflict, Mod: id, Version: pkg.Dependencies[id], Mods: []string{p.id}})
		}
	}
	return blockers, nil
}

// verifyAll verifies each package and collects all decisions that are missing.
func (w *installer) verifyAll(ctx context.Context) ([]commands.DirectPackage, error) {
	var packages []commands.DirectPackage
	var final, open []Blocker
	var all []PlannedPackage
	more := false
	service := w.service(w.plan.Root)
	for _, p := range w.needed {
		wanted := p.id == w.plan.Change.Mod
		known := knownID(w.status.index, p.repository, p.id)
		if known == "" && strings.EqualFold(p.repository, w.plan.Change.Repository) {
			known = w.plan.Change.RepositoryID
		}
		release, err := w.verify(ctx, w.envelopes[w.url(p)], github.Wanted{
			Repository: "https://github.com/" + p.repository, RepositoryID: known, Tag: p.tag, PackageID: p.id, Version: p.version,
		})
		if err != nil {
			return nil, err
		}
		sha := release.Artifact.ArchiveSHA256
		if old, ok := w.status.index.Locked(p.id); ok && old.Version == p.version && !strings.EqualFold(old.SHA256, sha) {
			final = append(final, Blocker{Kind: KindReleaseReplaced, Mod: p.id, Version: p.version, SHA256: sha})
		}
		pkg, signer := release.Package, release.Signer
		planned := PlannedPackage{p.id, p.version, strings.TrimPrefix(signer.Repository, "https://github.com/"), signer.RepositoryID, sha}
		all = append(all, planned)
		if reservation, ok := w.reserved[p.id]; ok && !reservation.allows(planned.Repository, planned.RepositoryID) {
			final = append(final, Blocker{Kind: KindReserved, Mod: p.id, Version: p.version, Packages: []PlannedPackage{planned}})
		}
		blockers, err := w.checkProviders(p, pkg)
		if err != nil {
			return nil, err
		}
		final = append(final, blockers...)
		if !wanted && !w.expected(planned) {
			more = true
		}
		w.usesLoader = w.usesLoader || pkg.Engine.ModLoader != ""
		rating := compatibility.Evaluate(pkg, clientTarget(w.plan.GameSHA256, w.plan.Change.GameBuild))
		switch rating.Status {
		case compatibility.Tested, compatibility.Supported:
		case compatibility.Incompatible:
			final = append(final, Blocker{Kind: KindIncompatible, Mod: p.id, Version: p.version})
		default:
			if !slices.Contains(w.decisions.UnknownBuild, BuildDecision{p.id, p.version, sha, w.plan.GameSHA256}) {
				open = append(open, Blocker{Kind: KindUnknownBuild, Mod: p.id, Version: p.version, SHA256: sha, GameSHA256: w.plan.GameSHA256, TestedBuilds: pkg.TestedBuilds})
			}
		}
		item := commands.DirectPackage{Release: release, Wanted: wanted}
		scan, err := service.Scan(ctx, w.status.index.Project, item)
		if err != nil {
			return nil, localError(err)
		}
		info, err := describe(release, scan)
		if err != nil {
			return nil, err
		}
		if wanted {
			w.info = info
		}
		blocker := Blocker{Mod: p.id, Version: p.version, SHA256: sha, Scan: &info.Scan}
		switch {
		case scan.Flagged() && w.decisions.flagged(sha, scan.Fingerprints()):
			item.Security.AcknowledgeFindings = scan.Fingerprints()
		case scan.Flagged():
			blocker.Kind = KindFlagged
			open = append(open, blocker)
		case scan.Unscanned() && slices.Contains(w.decisions.Unscanned, sha):
			item.Security.AllowUnscanned = []string{sha}
		case scan.Unscanned():
			blocker.Kind = KindUnscanned
			open = append(open, blocker)
		}
		packages = append(packages, item)
	}
	if more {
		final = append(final, Blocker{Kind: KindMorePackages, Mod: w.plan.Change.Mod, Version: w.plan.Change.Version, Packages: all})
	}
	// What cannot be accepted comes first, so that nobody is asked in vain.
	return packages, blocked(StepVerify, append(final, open...))
}
