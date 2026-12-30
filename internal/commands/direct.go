package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/runtimevendor"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
	"github.com/rafal-zelek/motortown-mod-federation/runtime"
)

// This file changes single mods for a launcher. Unlike apply, it resolves
// nothing: the caller brings verified releases, and all other installed mods
// stay as they are. So a removal needs no network.

// RuntimePackage owns the files of UE4SS and the Lua host.
const RuntimePackage = runtimePackageID

// DirectPackage is a verified release to install. Packages of one change are
// ordered: dependencies first.
type DirectPackage struct {
	// Release must hold its Archive in memory.
	Release *github.Resolved
	// Wanted packages are recorded in the profile. The others are there only
	// because a wanted one needs them.
	Wanted bool
	// Security are new decisions about exactly these bytes.
	Security manifest.SecurityPolicy
}

type DirectChange struct {
	Install []DirectPackage
	Remove  string
	Label   string
	// Check runs under the installation lock, right before anything is written.
	Check func() error
}

type DirectResult struct {
	Removed []string
	// RuntimeRemoved means that UE4SS went with the last mod that used it.
	RuntimeRemoved bool
	// Kept are changed files that stay in the game folder.
	Kept []string
}

var (
	ErrNotInstalled = errors.New("the mod is not installed")
	// ErrOtherProfile means that another settings file manages the game folder.
	ErrOtherProfile = errors.New("another installation manages this game folder")
)

// DependencyError means that a change would leave Package without the exact
// version of Needs.
type DependencyError struct {
	Package, Needs, Version, Installed string
}

func (e *DependencyError) Error() string {
	if e.Installed == "" {
		return fmt.Sprintf("%s needs %s %s", e.Package, e.Needs, e.Version)
	}
	return fmt.Sprintf("%s needs %s %s, not %s", e.Package, e.Needs, e.Version, e.Installed)
}

// IncompatibleError means that a package does not run on this game at all.
type IncompatibleError struct{ error }

func (e *IncompatibleError) Unwrap() error { return e.error }

// Installed is what a game folder and its records say.
type Installed struct {
	Project manifest.Project
	// Lock is empty when the record is lost.
	Lock  manifest.Lock
	Index ownership.Index
	// IndexSHA256 identifies the installed state, and is empty without one.
	IndexSHA256 string
	// Owner is another settings file that manages the folder, or empty.
	Owner string
}

// Claimed returns the packages that own files in the game folder, sorted, and
// without the shared runtime.
func (i Installed) Claimed() []string {
	seen := make(map[string]bool)
	for _, claim := range i.Index.Claims {
		if claim.Package != runtimePackageID {
			seen[claim.Package] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// Locked returns the record of a package.
func (i Installed) Locked(id string) (manifest.LockedPackage, bool) {
	n := slices.IndexFunc(i.Lock.Packages, func(p manifest.LockedPackage) bool { return p.ID == id })
	if n < 0 {
		return manifest.LockedPackage{}, false
	}
	return i.Lock.Packages[n], true
}

// InspectDirect reads the state of a game folder without changing anything. It
// does not need the settings file to exist.
func (s Service) InspectDirect(path string) (Installed, error) {
	var result Installed
	p, err := s.readProfile(path, true)
	if errors.Is(err, fs.ErrNotExist) {
		p.ownershipPath = filepath.Join(s.Root, ".mtpm", "ownership.json")
	} else if err != nil {
		return result, err
	}
	result.Project, result.Lock = p.project, p.lock
	data, err := os.ReadFile(p.ownershipPath)
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.IndexSHA256 = hash(data)
	if result.Index, err = ownership.Load(p.ownershipPath); err != nil {
		return result, err
	}
	if !p.owns(result.Index) {
		result.Owner = result.Index.ProjectPath
		return result, nil
	}
	return result, p.refuseInstalledDev(result.Index)
}

// owns reports whether the index belongs to this profile. In direct mode the
// folder also passes to it when its old settings file is gone or nothing is
// installed.
func (p *profile) owns(index ownership.Index) bool {
	if index.ProjectPath == "" || index.ProjectPath == p.projectPath {
		return true
	}
	if !p.adopts {
		return false
	}
	_, err := os.Stat(index.ProjectPath)
	return len(index.Claims) == 0 || errors.Is(err, fs.ErrNotExist)
}

// ScanResult is what the publisher's VirusTotal scan says about a package, and
// what of it nobody accepted yet.
type ScanResult = verdict

// Flagged reports findings that nobody accepted, and Unscanned a missing scan
// that nobody accepted.
func (v verdict) Flagged() bool   { return len(v.open) > 0 && v.refusal != "" }
func (v verdict) Unscanned() bool { return v.scan == scanNone && v.refusal != "" }

// Fingerprints are the findings that nobody accepted.
func (v verdict) Fingerprints() []string { return v.open }

// Report is the scan the verdict is based on, or nil, and Findings are its
// findings.
func (v verdict) Report() *vt.VTReport         { return v.report }
func (v verdict) Findings() []security.Finding { return v.findings }

// Scan reviews the scan of a release against the recorded and the new decisions.
func (s Service) Scan(ctx context.Context, project manifest.Project, pkg DirectPackage) (ScanResult, error) {
	return s.review(ctx, project.Security, policyFor(project, pkg), pkg.Release, nil, false)
}

func policyFor(project manifest.Project, pkg DirectPackage) manifest.SecurityPolicy {
	policy := project.Dependencies[pkg.Release.Package.ID].Security
	policy.AcknowledgeFindings = union(policy.AcknowledgeFindings, pkg.Security.AcknowledgeFindings)
	policy.AllowUnscanned = union(policy.AllowUnscanned, pkg.Security.AllowUnscanned)
	return policy
}

func union(a, b []string) []string {
	result := slices.Clone(a)
	for _, value := range b {
		if !slices.Contains(result, value) {
			result = append(result, value)
		}
	}
	return result
}

type directPlan struct {
	packages []install.Package
	remove   []string
	removed  []string
	// mods and needs describe the runtime index of the result.
	mods  []string
	needs map[string][]string
}

// planDirect updates the profile and the lock in p for the change and returns
// what the installer has to do. It writes nothing.
func (s Service) planDirect(ctx context.Context, p *profile, index ownership.Index, change DirectChange) (*directPlan, error) {
	plan := &directPlan{}
	target, err := p.gameTarget()
	if err != nil {
		return nil, err
	}
	claimed := make(map[string]bool)
	for _, claim := range index.Claims {
		claimed[claim.Package] = true
	}
	known, err := p.repositories()
	if err != nil {
		return nil, err
	}
	entries := make(map[string]manifest.LockedPackage)
	for _, entry := range p.lock.Packages {
		entries[entry.ID] = entry
	}
	reachable := func() map[string]bool {
		seen := make(map[string]bool)
		var visit func(string)
		visit = func(id string) {
			if !seen[id] {
				seen[id] = true
				for _, needed := range entries[id].DependsOn {
					name, _, _ := strings.Cut(needed, "@")
					visit(name)
				}
			}
		}
		for id := range p.project.Dependencies {
			visit(id)
		}
		return seen
	}
	before := reachable()
	if p.project.Dependencies == nil {
		p.project.Dependencies = make(map[string]manifest.Dependency)
	}
	for _, item := range change.Install {
		if err := sameRepository(item.Release.Package.ID, item.Release.Signer, known[item.Release.Package.ID]); err != nil {
			return nil, err
		}
		entry, pkg, err := s.lockDirect(ctx, p, target, item)
		if err != nil {
			return nil, err
		}
		entries[entry.ID], claimed[entry.ID] = entry, true
		plan.packages = append(plan.packages, pkg)
	}
	drop := make(map[string]bool)
	if id := change.Remove; id != "" {
		if _, recorded := entries[id]; id == runtimePackageID || !recorded && !claimed[id] {
			return nil, fmt.Errorf("%w: %s", ErrNotInstalled, id)
		}
		delete(p.project.Dependencies, id)
		drop[id] = true
	}
	after := reachable()
	for id := range entries {
		// What was not reachable before lost its record; it is not ours to judge.
		if before[id] && !after[id] {
			drop[id] = true
		}
	}
	for id := range drop {
		delete(entries, id)
		delete(claimed, id)
	}
	plan.removed = slices.Sorted(maps.Keys(drop))
	plan.remove = slices.Clone(plan.removed)
	delete(claimed, runtimePackageID)

	old, err := readRuntimeIndex(p.target.Root)
	if err != nil {
		return nil, err
	}
	// Files without a record still count: the game loads them.
	needs := make(map[string][]string)
	var mods []string
	for id := range claimed {
		entry, recorded := entries[id]
		if !recorded {
			needs[id] = old.Dependencies[id]
		}
		for _, needed := range entry.DependsOn {
			name, version, _ := strings.Cut(needed, "@")
			needs[id] = append(needs[id], name)
			have, ok := entries[name]
			if !ok && claimed[name] || ok && have.Version == version {
				continue
			}
			return nil, &DependencyError{id, name, version, have.Version}
		}
		for _, name := range needs[id] {
			if drop[name] {
				return nil, &DependencyError{id, name, "", ""}
			}
		}
		installing := slices.ContainsFunc(plan.packages, func(item install.Package) bool { return item.Archive.Manifest.ID == id })
		if entry.RuntimeMod || !installing && slices.Contains(old.Mods, id) {
			mods = append(mods, id)
		}
	}
	// The host starts mods in this order: dependencies first, like a full
	// install does.
	ordered := make(map[string]bool)
	var visit func(string)
	visit = func(id string) {
		if !ordered[id] {
			ordered[id] = true
			for _, needed := range slices.Sorted(slices.Values(needs[id])) {
				visit(needed)
			}
			if slices.Contains(mods, id) {
				plan.mods = append(plan.mods, id)
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(claimed)) {
		visit(id)
	}
	plan.needs = runtimeNeeds(plan.mods, needs)

	locked := target
	locked.Root = ""
	if len(plan.mods) == 0 {
		p.lock.Runtime = nil
		plan.remove = append(plan.remove, runtimePackageID)
	} else {
		locked = proposedRuntimeTarget(locked)
		if len(change.Install) > 0 {
			if err := s.rejectLegacyMods(p.target.Root, replacedMods(plan.packages)); err != nil {
				return nil, err
			}
			built, err := s.buildRuntime(ctx, p, plan.mods, plan.needs)
			if err != nil {
				return nil, err
			}
			p.lock.Runtime = &built.pin
			plan.packages = append(plan.packages, built.pkg)
		}
	}
	p.lock.LockfileVersion, p.lock.Project, p.lock.Target = 1, p.project.Project.Name, locked
	p.lock.Packages = nil
	for _, id := range slices.Sorted(maps.Keys(entries)) {
		p.lock.Packages = append(p.lock.Packages, entries[id])
	}
	return plan, nil
}

// lockDirect records one release in the profile and returns its lock entry.
func (s Service) lockDirect(ctx context.Context, p *profile, target manifest.Target, item DirectPackage) (manifest.LockedPackage, install.Package, error) {
	fail := func(err error) (manifest.LockedPackage, install.Package, error) {
		return manifest.LockedPackage{}, install.Package{}, fmt.Errorf("%s: %w", item.Release.Package.ID, err)
	}
	release := item.Release
	pkg := release.Package
	if pkg.ID == runtimePackageID {
		return fail(errors.New("this package ID is reserved for the bundled runtime"))
	}
	if pkg.Engine.ModLoader != "" {
		if target.ModLoaderVersion != "" && target.ModLoaderVersion != runtime.Version {
			return fail(fmt.Errorf("target.mod_loader_version %s differs from bundled runtime %s", target.ModLoaderVersion, runtime.Version))
		}
		target = proposedRuntimeTarget(target)
	}
	if err := pkg.CheckTarget(target); err != nil {
		return fail(&IncompatibleError{err})
	}
	rating := compatibility.Evaluate(pkg, target)
	if rating.Status == compatibility.Incompatible {
		return fail(&IncompatibleError{errors.New(rating.Reason)})
	}
	contract, err := compatibility.ContractSHA256(pkg)
	if err != nil {
		return fail(err)
	}
	archive, err := install.VerifyArchiveData(release.Archive, release.Artifact)
	if err != nil {
		return fail(err)
	}
	dependency := p.project.Dependencies[pkg.ID]
	values := config.DependencyConfig{Features: dependency.Features, Values: dependency.Config, Schema: archive.Schema, Defaults: archive.Defaults}
	if len(release.ConfigSchema) != 0 {
		values.Schema = release.ConfigSchema
	}
	effective, err := config.Resolve(pkg, values)
	if err != nil {
		return fail(err)
	}
	digest, err := config.Digest(pkg, values)
	if err != nil {
		return fail(err)
	}
	policy := policyFor(p.project, item)
	scan, err := s.review(ctx, p.project.Security, policy, release, nil, false)
	if err == nil && scan.refusal != "" {
		err = errors.New(scan.refusal)
	}
	if err != nil {
		return fail(err)
	}
	source := strings.TrimPrefix(release.Root.Repository, "https://github.com/")
	if _, wanted := p.project.Dependencies[pkg.ID]; wanted || item.Wanted {
		dependency.Source, dependency.Version, dependency.PackagePath = "github:"+source, pkg.Version, release.Artifact.PackagePath
		dependency.Asset, dependency.Commit, dependency.Security = "", "", policy
		p.project.Dependencies[pkg.ID] = dependency
	} else {
		p.project.Security.AcknowledgeFindings = union(p.project.Security.AcknowledgeFindings, item.Security.AcknowledgeFindings)
		p.project.Security.AllowUnscanned = union(p.project.Security.AllowUnscanned, item.Security.AllowUnscanned)
	}
	archive.Manifest.Replaces, _ = splitReplaced(pkg, dependency.KeepReplaced)
	return lockedPackage(release, source, target, rating, dependency, effective, digest, contract, scan), install.Package{Archive: archive, Config: values, RepositoryID: release.Signer.RepositoryID}, nil
}

type runtimeIndexFile struct {
	Mods         []string            `json:"mods"`
	Dependencies map[string][]string `json:"dependencies"`
}

func readRuntimeIndex(root string) (runtimeIndexFile, error) {
	var index runtimeIndexFile
	data, _, err := readSmallFile(root, runtimeIndexPath)
	if err != nil {
		return index, err
	}
	// A damaged index is written again, and tells nothing about the mods.
	if json.Unmarshal(data, &index) != nil {
		index = runtimeIndexFile{}
	}
	return index, nil
}

// PreviewDirect checks that a change can be made, without writing anything.
func (s Service) PreviewDirect(ctx context.Context, path string, change DirectChange) error {
	p, err := s.readProfile(path, true)
	if err != nil {
		return err
	}
	index, err := loadIndex(&p)
	if err != nil {
		return err
	}
	plan, err := s.planDirect(ctx, &p, index, change)
	if err != nil {
		return err
	}
	_, _, err = install.Preview(ctx, p.target, plan.packages, plan.remove, index, p.projectPath, p.lockPath)
	return err
}

// ApplyDirect makes the change in one transaction.
func (s Service) ApplyDirect(ctx context.Context, path string, change DirectChange) (DirectResult, error) {
	var result DirectResult
	err := s.mutate(ctx, path, true, func(p *profile, tx *install.Transaction, index ownership.Index) error {
		tx.Label = change.Label
		plan, err := s.planDirect(ctx, p, index, change)
		if err != nil {
			return err
		}
		updated, _, err := tx.Prepare(plan.packages, plan.remove, index)
		if err != nil {
			return err
		}
		var metadata []install.MetadataFile
		if len(change.Install) == 0 && len(plan.mods) > 0 {
			file, err := p.replaceRuntimeIndex(&updated, plan)
			if err != nil {
				return err
			}
			metadata = append(metadata, file)
		}
		desired, err := manifest.EditProject(p.desiredBytes, p.project)
		if err != nil {
			return err
		}
		if !bytes.Equal(desired, p.desiredBytes) {
			expected := hash(p.desiredBytes)
			metadata = append(metadata, install.MetadataFile{Path: p.projectPath, Data: desired, ExpectedSHA256: &expected})
		}
		digest := fileDigests(updated.Claims)
		for i := range p.lock.Packages {
			p.lock.Packages[i].FilesSHA256 = digest(p.lock.Packages[i].ID)
		}
		if p.lock.Runtime != nil {
			p.lock.Runtime.FilesSHA256 = digest(runtimePackageID)
		}
		lock, err := lockfile.Encode(p.lock)
		if err != nil {
			return err
		}
		expected := ""
		if p.lockBytes != nil {
			expected = hash(p.lockBytes)
		}
		metadata = append(metadata, install.MetadataFile{Path: p.lockPath, Data: lock, ExpectedSHA256: &expected})
		updated.ProjectPath, updated.LockSHA256, updated.DesiredSHA256 = p.projectPath, hash(lock), hash(desired)
		ownershipFile, err := indexFile(p.ownershipPath, updated)
		if err != nil {
			return err
		}
		if change.Check != nil {
			if err := change.Check(); err != nil {
				return err
			}
		}
		if err := tx.EnsureDataDirs(plan.mods); err != nil {
			return err
		}
		// What --locked remembers does not cover this change.
		if err := saveState(p, targetState{}); err != nil {
			return err
		}
		if err := tx.Commit(append(metadata, ownershipFile)); err != nil {
			return err
		}
		result.Removed, result.Kept = plan.removed, tx.Kept()
		had := func(index ownership.Index) bool {
			return slices.ContainsFunc(index.Claims, func(c ownership.Claim) bool { return c.Package == runtimePackageID })
		}
		result.RuntimeRemoved = had(index) && !had(updated)
		var gone []string
		for _, claim := range index.Claims {
			if !slices.ContainsFunc(updated.Claims, func(c ownership.Claim) bool { return c.Path == claim.Path }) {
				// The directory of a directory claim is gone too.
				gone = append(gone, claim.Path)
			}
		}
		tx.RemoveEmptyParents(gone)
		return nil
	})
	return result, err
}

// replaceRuntimeIndex rewrites only the list of mods, so that a removal needs
// none of the runtime's other files. Our own list is overwritten even if it was
// changed. The lock keeps the hash of the runtime archive that was installed.
func (p *profile) replaceRuntimeIndex(index *ownership.Index, plan *directPlan) (install.MetadataFile, error) {
	var file install.MetadataFile
	data, err := p.runtimeIndex(plan.mods, plan.needs)
	if err != nil {
		return file, err
	}
	name, err := ownership.SafePath(p.target.Root, runtimeIndexPath)
	if err != nil {
		return file, err
	}
	expected := ""
	if current, err := os.ReadFile(name); err == nil {
		expected = hash(current)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return file, err
	}
	index.Claims = slices.Clone(index.Claims)
	for i, claim := range index.Claims {
		if claim.Package == runtimePackageID && claim.Path == runtimeIndexPath {
			index.Claims[i].SHA256 = hash(data)
		}
	}
	return install.MetadataFile{Path: name, Data: data, ExpectedSHA256: &expected}, nil
}

// Recover finishes or undoes an interrupted change.
func (s Service) Recover(ctx context.Context, path string) error {
	return s.mutate(ctx, path, false, func(*profile, *install.Transaction, ownership.Index) error { return nil })
}

// ForeignLoader lists files of another mod loader in the game folder, or of a
// UE4SS that no index owns. The runtime cannot be installed next to them.
func ForeignLoader(root string, index ownership.Index) ([]string, error) {
	names, err := runtimevendor.Paths(manifest.Client)
	if err != nil {
		return nil, err
	}
	host, err := runtime.Files(false)
	if err != nil {
		return nil, err
	}
	for name := range host {
		names = append(names, runtimePrefix+name)
	}
	const win64 = runtimevendor.Win64Path + "/"
	// Places where older UE4SS versions and other proxies live.
	names = append(names, win64+"xinput1_3.dll", win64+"UE4SS.dll", win64+"UE4SS-settings.ini", win64+"Mods/mods.txt", runtimeIndexPath)
	owned := make(map[string]bool)
	for _, claim := range index.Claims {
		owned[ownership.Fold(claim.Path)] = true
	}
	found := make(map[string]bool)
	for _, name := range names {
		// These two are merged with what the player wrote, never replaced.
		if owned[ownership.Fold(name)] || name == runtimePrefix+"UE4SS-settings.ini" || name == runtimePrefix+"Mods/mods.txt" {
			continue
		}
		file, err := ownership.SafePath(root, name)
		if err != nil {
			return nil, err
		}
		if _, err := os.Lstat(file); err == nil {
			found[name] = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	for _, check := range []func(string) error{rejectHostConflict, rejectDebugMods} {
		var conflict *ConflictError
		if err := check(root); errors.As(err, &conflict) {
			for _, name := range conflict.Files {
				found[name] = true
			}
		} else if err != nil {
			return nil, err
		}
	}
	// A whole foreign UE4SS folder is one thing to move away.
	inside := func(name string) bool { return strings.HasPrefix(name, runtimePrefix) }
	if found[runtimePrefix+"UE4SS.dll"] {
		maps.DeleteFunc(found, func(name string, _ bool) bool { return inside(name) })
		found[strings.TrimSuffix(runtimePrefix, "/")] = true
	}
	return slices.Sorted(maps.Keys(found)), nil
}
