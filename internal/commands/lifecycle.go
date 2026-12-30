package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

type Overrides struct {
	Features map[string]bool
	Config   map[string]any
}

type editProfile func(*profile) (*github.Resolved, error)

func (s Service) mutate(ctx context.Context, path string, readLock bool, fn func(*profile, *install.Transaction, ownership.Index) error) error {
	initial, err := s.readProfile(path, false)
	if err != nil {
		return err
	}
	tx, err := install.Begin(ctx, initial.target, initial.projectPath, initial.lockPath)
	if err != nil {
		return err
	}
	defer tx.Close()
	p, err := s.readProfile(path, readLock)
	if err != nil {
		return err
	}
	if p.target != initial.target {
		return errors.New("profile target changed while acquiring the installation lock")
	}
	index, err := loadIndex(&p)
	if err != nil {
		return err
	}
	return fn(&p, tx, index)
}

func (s Service) apply(ctx context.Context, path string, locked bool, edit editProfile) error {
	// Before the transaction, which already writes to the game folder.
	initial, err := s.readProfile(path, false)
	if err != nil {
		return err
	}
	if err := initial.checkRoot(); err != nil {
		return err
	}
	if locked {
		if err := initial.refuseDev(lockedDev); err != nil {
			return err
		}
	}
	return s.mutate(ctx, path, true, func(p *profile, tx *install.Transaction, index ownership.Index) error {
		state, err := loadState(p)
		if err != nil {
			return err
		}
		s.useRoot(p, !locked, locked)
		if locked && p.oldLock != nil {
			return p.oldLock
		}
		if locked {
			if err := p.refuseDev(lockedDev); err != nil {
				return err
			}
		}
		if locked && edit == nil && p.lockBytes != nil {
			if done, err := s.keepCurrent(p, tx, index, state); done || err != nil {
				return err
			}
		}
		var seed *github.Resolved
		if edit != nil {
			seed, err = edit(p)
			if err != nil {
				return err
			}
		}
		resolved, cleanup, err := s.resolve(ctx, p, locked, seed, false, true)
		defer cleanup()
		if err != nil {
			return err
		}
		for _, origin := range resolved.origins {
			s.printf("%s\n", origin)
		}
		if s.Trust != nil && s.Trust.Warning() != "" {
			s.printf("WARNING: %s\n", s.Trust.Warning())
		}
		updated, warnings, err := tx.Prepare(resolved.packages, removed(index, resolved.packages), index)
		for _, warning := range warnings {
			s.printf("WARNING: %s\n", warning)
		}
		if err != nil {
			return err
		}
		secretChanges, err := secretFiles(p, index, updated)
		if err != nil {
			return err
		}
		defer clearMetadata(secretChanges)
		metadata := append([]install.MetadataFile(nil), secretChanges...)
		if !locked {
			// The settings file is the operator's: only the changed lines are
			// written, and nothing when there is nothing to record.
			desired, err := manifest.EditProject(p.desiredBytes, p.project)
			if err != nil {
				return fmt.Errorf("%s: %w", filepath.Base(p.projectPath), err)
			}
			if !bytes.Equal(desired, p.desiredBytes) {
				expected := hash(p.desiredBytes)
				p.desiredBytes = desired
				metadata = append(metadata, install.MetadataFile{Path: p.projectPath, Data: desired, ExpectedSHA256: &expected})
			}
		}
		// --locked installs from the lock and never writes it, so the profile
		// files may be mounted read-only.
		lock := p.lockBytes
		digest := fileDigests(updated.Claims)
		refresh := false
		if locked {
			expected, complete := lockedDigests(p.lock)
			for id, want := range expected {
				refresh = refresh || want != digest(id)
			}
			refresh = refresh || !complete
		} else {
			for i := range resolved.lock.Packages {
				resolved.lock.Packages[i].FilesSHA256 = digest(resolved.lock.Packages[i].ID)
			}
			if resolved.lock.Runtime != nil {
				resolved.lock.Runtime.FilesSHA256 = digest(runtimePackageID)
			}
			if lock, err = lockfile.Encode(resolved.lock); err != nil {
				return err
			}
			if !bytes.Equal(lock, p.lockBytes) {
				var expected string
				if p.lockBytes != nil {
					expected = hash(p.lockBytes)
				}
				metadata = append(metadata, install.MetadataFile{Path: p.lockPath, Data: lock, ExpectedSHA256: &expected})
			}
		}
		updated.ProjectPath = p.projectPath
		updated.LockSHA256 = hash(lock)
		updated.DesiredSHA256 = hash(p.desiredBytes)
		ownershipFile, err := indexFile(p.ownershipPath, updated)
		if err != nil {
			return err
		}
		packageChanges, err := tx.HasPackageChanges()
		if err != nil {
			return err
		}
		restart := restartReasons(p, index, resolved, packageChanges)
		// Before the commit, so that an unusable data path changes no package.
		if err := tx.EnsureDataDirs(runtimeMods(resolved.packages)); err != nil {
			return err
		}
		// An install checked differently counts only once it is committed.
		now := s.verification()
		if state.Verified != nil && (now == nil || *state.Verified != *now) {
			state.Verified = nil
			if err := saveState(p, state); err != nil {
				return err
			}
		}
		if err := tx.Commit(append(metadata, ownershipFile)); err != nil {
			return err
		}
		state.Verified = now
		if err := saveState(p, state); err != nil {
			return err
		}
		for _, decision := range resolved.decisions {
			s.printf("Accepted in %s: %s\n", filepath.Base(p.projectPath), decision)
		}
		if refresh {
			s.printf("Offline starts are off for this lock: %s\n", refreshLock)
		}
		s.reportRestart(p, restart)
		return nil
	})
}

func restartReasons(p *profile, index ownership.Index, resolved resolution, packageChanges bool) []string {
	var reasons []string
	if packageChanges {
		reasons = append(reasons, "package files changed")
	}
	// The lock describes the previous installation only when it matches the
	// target's recorded state. An operator can replace the lock for rollback.
	var previous map[string]manifest.LockedPackage
	if p.lockBytes != nil && index.LockSHA256 == hash(p.lockBytes) {
		previous = make(map[string]manifest.LockedPackage, len(p.lock.Packages))
		for _, pin := range p.lock.Packages {
			previous[pin.ID] = pin
		}
	}
	for _, current := range resolved.lock.Packages {
		old, installed := previous[current.ID]
		delete(previous, current.ID)
		if installed && (old.Version != current.Version || old.PackagePath != current.PackagePath ||
			old.PackageManifestSHA256 != current.PackageManifestSHA256 || old.SHA256 != current.SHA256) && !packageChanges {
			reasons = append(reasons, current.ID+" package changed")
		}
		for _, name := range resolved.restartFeatures[current.ID] {
			before := old.FeatureValues[name] || slices.Contains(old.Features, name)
			after := current.FeatureValues[name] || slices.Contains(current.Features, name)
			if before != after && (installed || packageChanges) {
				reasons = append(reasons, current.ID+"."+name)
			}
		}
	}
	if !packageChanges {
		for _, id := range slices.Sorted(maps.Keys(previous)) {
			reasons = append(reasons, id+" package removed")
		}
	}
	return reasons
}

func (s Service) reportRestart(p *profile, reasons []string) {
	if len(reasons) > 0 && p.project.Install.RestartPolicy != "none" {
		s.printf("Restart required: %s\n", strings.Join(reasons, ", "))
	}
}

func loadIndex(p *profile) (ownership.Index, error) {
	index, err := ownership.Load(p.ownershipPath)
	if err != nil {
		return index, err
	}
	if !p.owns(index) {
		return index, fmt.Errorf("target ownership belongs to profile %q: %w", index.ProjectPath, ErrOtherProfile)
	}
	return index, p.refuseInstalledDev(index)
}

func indexFile(path string, index ownership.Index) (install.MetadataFile, error) {
	data, err := json.MarshalIndent(index, "", "  ")
	return install.MetadataFile{Path: path, Data: append(data, '\n')}, err
}

// removed lists the installed packages that are not among the wanted ones.
func removed(index ownership.Index, wanted []install.Package) []string {
	kept := make(map[string]bool)
	for _, pkg := range wanted {
		kept[pkg.Archive.Manifest.ID] = true
	}
	result := make(map[string]bool)
	for _, c := range index.Claims {
		if !kept[c.Package] {
			result[c.Package] = true
		}
	}
	return slices.Sorted(maps.Keys(result))
}

func (s Service) Add(ctx context.Context, path string, source resolver.SourceSelector, over Overrides) error {
	if s.Source == nil {
		return errNoSource
	}
	return s.apply(ctx, path, false, func(p *profile) (*github.Resolved, error) {
		target, err := p.gameTarget()
		if err != nil {
			return nil, err
		}
		release, err := s.Source.Resolve(ctx, source, proposedRuntimeTarget(target))
		if err != nil {
			return nil, err
		}
		if p.project.Dependencies == nil {
			p.project.Dependencies = make(map[string]manifest.Dependency)
		}
		commit := ""
		if resolver.IsCommit(source.Selector) {
			commit = source.Selector
		}
		id := release.Package.ID
		previous, exists := p.project.Dependencies[id]
		if exists && previous.Dev != "" {
			// Back to a release. The settings of the working copy stay.
			s.printf("%s: the release replaces %s\n", id, devMark(previous.Dev))
			over = keepSettings(previous, over)
		} else if exists {
			if previous.Version != release.Package.Version {
				release.Close()
				return nil, fmt.Errorf("%s is already declared; use update --to for an exact version change", id)
			}
			release.Close()
			return nil, fmt.Errorf("%s is already declared", id)
		}
		p.project.Dependencies[id] = manifest.Dependency{
			Commit: commit, Version: release.Package.Version, Source: "github:" + resolver.RepositoryName(source.RepositoryURL),
			PackagePath: release.Artifact.PackagePath, Features: over.Features, Config: over.Config,
			KeepReplaced: previous.KeepReplaced, Security: previous.Security,
		}
		return release, nil
	})
}

func (s Service) Install(ctx context.Context, path string, locked bool) error {
	return s.apply(ctx, path, locked, nil)
}

func (s Service) UpdateTo(ctx context.Context, path, id, version string) error {
	if err := manifest.ValidateExactVersion(version); err != nil {
		return err
	}
	return s.apply(ctx, path, false, func(p *profile) (*github.Resolved, error) {
		dep, exists := p.project.Dependencies[id]
		if !exists {
			return nil, fmt.Errorf("%s is not a direct dependency", id)
		}
		if dep.Dev != "" {
			return nil, fmt.Errorf("%s is %s; switch to a release with mtpm add <its GitHub address>@%s", id, devMark(dep.Dev), version)
		}
		dep.Version, dep.Asset, dep.Commit = version, "", ""
		p.project.Dependencies[id] = dep
		return nil, nil
	})
}

// UpdateNotice is one line of update --check. Without Latest the mod has no
// newer final release to offer.
type UpdateNotice struct {
	ID, Current, Latest string
	// Prerelease is the newest prerelease above Current of a mod without a
	// final release.
	Prerelease string
}

func (n UpdateNotice) String() string {
	if n.Latest != "" {
		return fmt.Sprintf("%s %s -> %s", n.ID, n.Current, n.Latest)
	}
	line := fmt.Sprintf("%s %s: no newer final release", n.ID, n.Current)
	if n.Prerelease != "" {
		line += "; newest prerelease is " + n.Prerelease
	}
	return line
}

func (s Service) UpdateCheck(ctx context.Context, path string) ([]UpdateNotice, error) {
	p, err := s.readProfile(path, true)
	if err != nil {
		return nil, err
	}
	s.useRoot(&p, false, false)
	known, err := p.repositories()
	if err != nil {
		return nil, err
	}
	var notices []UpdateNotice
	for _, id := range slices.Sorted(maps.Keys(p.project.Dependencies)) {
		dep := p.project.Dependencies[id]
		if dep.Dev != "" {
			s.printf("%s %s: no release to compare\n", id, devMark(dep.Dev))
			continue
		}
		repo := resolver.RepositoryName(dep.Source)
		if repo == "" {
			repo = resolver.RepositoryName(p.project.Source.Repository)
		}
		if s.Source == nil {
			return nil, errNoSource
		}
		release, err := s.Source.Resolve(ctx, selector(repo, id, dep.PackagePath, resolver.Latest), proposedRuntimeTarget(p.project.Target))
		var noFinal *github.NoFinalReleaseError
		if errors.As(err, &noFinal) {
			notice := UpdateNotice{ID: id, Current: dep.Version}
			if isNewer(noFinal.Newest, dep.Version) {
				notice.Prerelease = noFinal.Newest
			}
			notices = append(notices, notice)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		latest := release.Package.Version
		err = errors.Join(sameRepository(id, release.Signer, known[id]), release.Close())
		if err != nil {
			return nil, err
		}
		if isNewer(latest, dep.Version) {
			notices = append(notices, UpdateNotice{ID: id, Current: dep.Version, Latest: latest})
		}
	}
	return notices, nil
}

func (s Service) Remove(ctx context.Context, path, id string) error {
	return s.apply(ctx, path, false, func(p *profile) (*github.Resolved, error) {
		if _, exists := p.project.Dependencies[id]; !exists {
			return nil, fmt.Errorf("%s is not a direct dependency", id)
		}
		delete(p.project.Dependencies, id)
		return nil, nil
	})
}

func (s Service) Uninstall(ctx context.Context, path string) error {
	return s.mutate(ctx, path, false, func(p *profile, tx *install.Transaction, index ownership.Index) error {
		updated, warnings, err := tx.Prepare(nil, removed(index, nil), index)
		for _, warning := range warnings {
			s.printf("WARNING: %s\n", warning)
		}
		if err != nil {
			return err
		}
		file, err := indexFile(p.ownershipPath, updated)
		if err != nil {
			return err
		}
		packageChanges, err := tx.HasPackageChanges()
		if err != nil {
			return err
		}
		// Nothing is installed now, whatever the profile and lock still say.
		state, err := loadState(p)
		if err != nil {
			return err
		}
		state.Verified = nil
		if err := saveState(p, state); err != nil {
			return err
		}
		if err := tx.Commit([]install.MetadataFile{file}); err != nil {
			return err
		}
		if packageChanges {
			s.reportRestart(p, []string{"package files changed"})
		}
		return nil
	})
}

// Prune clears generated profile metadata after uninstall. Removing the
// operator's project file requires an explicit request.
func (s Service) Prune(ctx context.Context, path string, removeProfile bool) error {
	return s.mutate(ctx, path, false, func(p *profile, tx *install.Transaction, index ownership.Index) error {
		if len(index.Claims) != 0 {
			return errors.New("uninstall owned packages before pruning metadata")
		}
		files := []install.MetadataFile{{Path: p.lockPath, Delete: true}, {Path: p.ownershipPath, Delete: true}}
		if _, _, err := tx.Prepare(nil, nil, index); err != nil {
			return err
		}
		if err := tx.Commit(files); err != nil {
			return err
		}
		if !removeProfile {
			return nil
		}
		// The profile locates the target journal. Remove it only after
		// generated metadata is committed and recovery is complete.
		current, err := os.ReadFile(p.projectPath)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, p.desiredBytes) {
			return errors.New("profile changed during prune; desired file preserved")
		}
		return os.Remove(p.projectPath)
	})
}

func (s Service) Inspect(ctx context.Context, path string, locked, preview, findingsOnly bool) error {
	p, err := s.readProfile(path, true)
	if err != nil {
		return err
	}
	if !findingsOnly {
		if err := p.checkRoot(); err != nil {
			return err
		}
	}
	if locked && p.oldLock != nil {
		return p.oldLock
	}
	if locked {
		if err := p.refuseDev(lockedDev); err != nil {
			return err
		}
	}
	s.useRoot(&p, false, locked)
	resolved, cleanup, err := s.resolve(ctx, &p, locked, nil, findingsOnly, false)
	defer cleanup()
	if err != nil {
		return err
	}
	if preview {
		index, err := loadIndex(&p)
		if err != nil {
			return err
		}
		remove := removed(index, resolved.packages)
		next, warnings, err := install.Preview(ctx, p.target, resolved.packages, remove, index, p.projectPath, p.lockPath)
		if err != nil {
			return err
		}
		files, err := secretFiles(&p, index, next)
		if err != nil {
			return err
		}
		clearMetadata(files)
		for _, pkg := range resolved.lock.Packages {
			s.printf("install %s@%s from %s (%s)%s\n", pkg.ID, pkg.Version, resolver.RepositoryName(pkg.Source), pkg.Asset, neededBy(&p, resolved.packages, pkg.ID))
		}
		for _, pkg := range resolved.packages {
			if pkg.Dev != "" {
				s.printf("install %s@%s %s\n", pkg.Archive.Manifest.ID, pkg.Archive.Manifest.Version, devMark(pkg.Dev))
			}
		}
		for _, id := range remove {
			s.printf("remove %s\n", id)
		}
		for _, warning := range warnings {
			s.printf("WARNING: %s\n", warning)
		}
	}
	return nil
}

// neededBy says why a package that the settings file does not name is installed.
func neededBy(p *profile, packages []install.Package, id string) string {
	if _, direct := p.project.Dependencies[id]; direct {
		return ""
	}
	var dependents []string
	for _, pkg := range packages {
		if _, needs := pkg.Archive.Manifest.Dependencies[id]; needs {
			dependents = append(dependents, pkg.Archive.Manifest.ID)
		}
	}
	return ", needed by " + strings.Join(dependents, ", ")
}

func (s Service) Doctor(path string) error {
	p, err := s.readProfile(path, false)
	if err != nil {
		return err
	}
	index, err := loadIndex(&p)
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(index.Dev)) {
		s.printf("%s %s\n", id, devMark(index.Dev[id]))
	}
	drift, err := ownership.Drift(p.target.Root, index)
	if err != nil {
		return err
	}
	if index.DesiredSHA256 != "" && hash(p.desiredBytes) != index.DesiredSHA256 {
		drift = append(drift, "desired file modified since install")
	}
	lock, err := os.ReadFile(p.lockPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if index.LockSHA256 != "" && hash(lock) != index.LockSHA256 {
		drift = append(drift, "lockfile changed or missing since install")
	}
	if err := s.rejectLegacyMods(p.target.Root, index.Replaces); err != nil {
		drift = append(drift, err.Error())
	}
	if index.DesiredSHA256 == "" {
		s.printf("No installed profile recorded\n")
	}
	problems, err := s.loaderProblems(&p, index)
	if err != nil {
		return err
	}
	drift = append(drift, problems...)
	if len(drift) > 0 {
		return errors.New(strings.Join(drift, "\n"))
	}
	s.printf("No recorded drift\n")
	return nil
}

func isNewer(latest, current string) bool {
	a, errA := semver.StrictNewVersion(latest)
	b, errB := semver.StrictNewVersion(current)
	return errA == nil && errB == nil && a.GreaterThan(b)
}
