package commands

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

// This file installs mods from an author's working copy. Nothing attests them,
// so they never pass for a release: they need runtime.hot_reload, --locked and
// launchers refuse them, and the lock only names them.

const (
	defaultRecipe = "creator-release.toml"
	defaultBuild  = "mod"
	lockedDev     = "--locked installs only attested releases"
)

// devMark describes a working copy wherever a command names a mod.
func devMark(path string) string { return "DEV (unverified, from " + path + ")" }

type devPackage struct {
	release.DevPackage
	// path is the working copy as the settings file names it.
	path string
}

// refuseDev fails if the settings or the lock name a working copy.
func (p *profile) refuseDev(reason string) error {
	for _, id := range slices.Sorted(maps.Keys(p.project.Dependencies)) {
		if dev := p.project.Dependencies[id].Dev; dev != "" {
			return fmt.Errorf("%s, but %s is %s. Switch it to a release with mtpm add, or remove it", reason, id, devMark(dev))
		}
	}
	if len(p.lock.Dev) > 0 {
		return fmt.Errorf("%s, but %s was written with DEV mods installed: %s. Run mtpm install without --locked once", reason, filepath.Base(p.lockPath), strings.Join(p.lock.Dev, ", "))
	}
	return nil
}

// refuseInstalledDev stops a launcher that would take over a game folder with a
// working copy in it.
func (p *profile) refuseInstalledDev(index ownership.Index) error {
	if !p.adopts {
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(index.Dev)) {
		return fmt.Errorf("this installation takes only attested releases, but %s is %s. Remove it with mtpm", id, devMark(index.Dev[id]))
	}
	return nil
}

// allowDev checks the developer switch.
func (p *profile) allowDev() error {
	if !p.project.Runtime.HotReload {
		return fmt.Errorf("a DEV mod is not verified by anyone, so it needs the developer switch. Put this in %s first:\n\n[runtime]\nhot_reload = true", filepath.Base(p.projectPath))
	}
	if p.project.Security.RequireIndependent {
		return errors.New("security.require_independent refuses mods without a scan report, and a DEV mod has none")
	}
	return nil
}

// packDev packs the working copy that a dependency names, once per command.
func (p *profile) packDev(ctx context.Context, dep manifest.Dependency) ([]release.DevPackage, error) {
	key := dep.Dev + "\n" + dep.Build
	if packages, ok := p.dev[key]; ok {
		return packages, nil
	}
	from := func(directory, name string) string {
		if filepath.IsAbs(name) {
			return filepath.Clean(name)
		}
		return filepath.Join(directory, filepath.FromSlash(name))
	}
	recipe := from(filepath.Dir(p.projectPath), dep.Dev)
	info, err := os.Stat(recipe)
	if err != nil {
		return nil, fmt.Errorf("working copy: %w", err)
	}
	if info.IsDir() {
		recipe = filepath.Join(recipe, defaultRecipe)
		if _, err := os.Stat(recipe); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s has no %s; name the folder of the recipe, or the recipe itself", dep.Dev, defaultRecipe)
		}
	}
	build := dep.Build
	if build == "" {
		build = defaultBuild
	}
	input := from(filepath.Dir(recipe), build)
	if info, err := os.Stat(input); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder; name the folder with the finished files, the one you give to mtmod bundle: mtpm add --dev %s --build FOLDER", input, dep.Dev)
	}
	packages, err := release.PackDev(ctx, recipe, input)
	if err != nil {
		return nil, fmt.Errorf("working copy %s: %w", dep.Dev, err)
	}
	if p.dev == nil {
		p.dev = make(map[string][]release.DevPackage)
	}
	p.dev[key] = packages
	return packages, nil
}

// devPackage packs one declared working copy.
func (p *profile) devPackage(ctx context.Context, id string) (devPackage, error) {
	dep := p.project.Dependencies[id]
	packages, err := p.packDev(ctx, dep)
	if err != nil {
		return devPackage{}, fmt.Errorf("%s: %w", id, err)
	}
	for _, pkg := range packages {
		if pkg.Manifest.ID == id {
			return devPackage{pkg, dep.Dev}, nil
		}
	}
	return devPackage{}, fmt.Errorf("the recipe in %s has no mod %s; run mtpm remove %s", dep.Dev, id, id)
}

// devPackages packs all declared working copies.
func (p *profile) devPackages(ctx context.Context) (map[string]devPackage, error) {
	result := make(map[string]devPackage)
	for _, id := range slices.Sorted(maps.Keys(p.project.Dependencies)) {
		if p.project.Dependencies[id].Dev == "" {
			continue
		}
		if err := p.allowDev(); err != nil {
			return nil, fmt.Errorf("%s is %s: %w", id, devMark(p.project.Dependencies[id].Dev), err)
		}
		pkg, err := p.devPackage(ctx, id)
		if err != nil {
			return nil, err
		}
		result[id] = pkg
	}
	return result, nil
}

// installDev checks a working copy like a release, except for who made it, and
// returns it for the installer.
func (s Service) installDev(p *profile, target manifest.Target, dev devPackage) (install.Package, error) {
	pkg := dev.Manifest
	var none install.Package
	if pkg.ID == runtimePackageID {
		return none, errors.New("this package ID is reserved for the bundled runtime")
	}
	if err := pkg.CheckTarget(target); err != nil {
		return none, err
	}
	s.printf("%s@%s %s\n", pkg.ID, pkg.Version, devMark(dev.path))
	rating := compatibility.Evaluate(pkg, target)
	s.printf("%s@%s compatibility %s: %s\n", pkg.ID, pkg.Version, rating.Status, rating.Reason)
	if err := rating.Check(s.Strict || p.project.Install.StrictCompatibility); err != nil {
		return none, err
	}
	archive, err := install.VerifyArchiveData(dev.Archive, dev.Artifact)
	if err != nil {
		return none, err
	}
	dependency := p.project.Dependencies[pkg.ID]
	values := config.DependencyConfig{Features: dependency.Features, Values: dependency.Config, Schema: archive.Schema, Defaults: archive.Defaults}
	if _, err := config.Resolve(pkg, values); err != nil {
		return none, err
	}
	archive.Manifest.Replaces, _ = splitReplaced(pkg, dependency.KeepReplaced)
	return install.Package{Archive: archive, Config: values, Dev: dev.path}, nil
}

// AddDev installs the mods of a working copy that are for the target of the
// profile. directory is the folder of the recipe or the recipe; build, if not
// empty, is the folder with the finished files, relative to the recipe.
func (s Service) AddDev(ctx context.Context, path, directory, build string, over Overrides) error {
	directory, err := filepath.Abs(directory)
	if err != nil {
		return err
	}
	initial, err := s.readProfile(path, false)
	if err != nil {
		return err
	}
	if err := initial.allowDev(); err != nil {
		return err
	}
	return s.apply(ctx, path, false, func(p *profile) (*github.Resolved, error) {
		target, err := p.gameTarget()
		if err != nil {
			return nil, err
		}
		packages, err := p.packDev(ctx, manifest.Dependency{Dev: directory, Build: build})
		if err != nil {
			return nil, err
		}
		var wanted []string
		var other error
		for _, pkg := range packages {
			if err := pkg.Manifest.CheckTarget(target); err != nil {
				other = fmt.Errorf("%s: %w", pkg.Manifest.ID, err)
				continue
			}
			wanted = append(wanted, pkg.Manifest.ID)
		}
		if len(wanted) == 0 {
			return nil, fmt.Errorf("%w; nothing was installed", other)
		}
		if len(wanted) > 1 && len(over.Features)+len(over.Config) > 0 {
			return nil, fmt.Errorf("%s holds several mods for this target: %s. Set their features and config in the settings file", directory, strings.Join(wanted, ", "))
		}
		if p.project.Dependencies == nil {
			p.project.Dependencies = make(map[string]manifest.Dependency)
		}
		for _, id := range wanted {
			previous, exists := p.project.Dependencies[id]
			if exists && previous.Dev == "" {
				s.printf("%s: the working copy replaces version %s from %s\n", id, previous.Version, previous.Source)
			}
			settings := keepSettings(previous, over)
			p.project.Dependencies[id] = manifest.Dependency{
				Dev: directory, Build: build, Features: settings.Features, Config: settings.Config,
				KeepReplaced: previous.KeepReplaced, Security: previous.Security,
			}
		}
		return nil, nil
	})
}

// keepSettings adds new settings to those that a mod already has.
func keepSettings(previous manifest.Dependency, over Overrides) Overrides {
	features := maps.Clone(previous.Features)
	if features == nil {
		features = make(map[string]bool)
	}
	maps.Copy(features, over.Features)
	return Overrides{Features: features, Config: mergeConfig(previous.Config, over.Config)}
}

func mergeConfig(old, over map[string]any) map[string]any {
	merged := maps.Clone(old)
	if merged == nil {
		merged = make(map[string]any)
	}
	for key, value := range over {
		before, wasTable := merged[key].(map[string]any)
		after, isTable := value.(map[string]any)
		if wasTable && isTable {
			value = mergeConfig(before, after)
		}
		merged[key] = value
	}
	return merged
}

// DevSync is what SyncDev did.
type DevSync struct {
	// Path is the working copy; empty if the mod is installed from a release, or
	// without mtpm.
	Path string
	// Changed are the files that were written or deleted, relative to root.
	Changed []string
}

// String is one line for the author.
func (d DevSync) String() string {
	line := devMark(d.Path) + ": "
	switch len(d.Changed) {
	case 0:
		return line + "no file changed"
	case 1:
		return line + d.Changed[0] + " updated"
	}
	return line + fmt.Sprintf("%d files updated", len(d.Changed))
}

// SyncDev updates the installed files of one mod from its working copy, for a
// reload. It uses the settings file that manages the game folder root. It needs
// no network and touches no other mod, UE4SS or the lock.
func (s Service) SyncDev(ctx context.Context, root, id string) (DevSync, error) {
	var result DevSync
	root, err := filepath.Abs(root)
	if err != nil {
		return result, err
	}
	indexPath := filepath.Join(root, ".mtpm", "ownership.json")
	index, err := ownership.Load(indexPath)
	if err != nil || index.Dev[id] == "" {
		return result, err
	}
	err = s.mutate(ctx, index.ProjectPath, false, func(p *profile, tx *install.Transaction, index ownership.Index) error {
		if here, err := sameFolder(root, p.target.Root); err != nil {
			return err
		} else if !here {
			return fmt.Errorf("%s manages %s, not %s", p.projectPath, p.target.Root, root)
		}
		dependency := p.project.Dependencies[id]
		if dependency.Dev == "" {
			return fmt.Errorf("%s no longer names a working copy for %s; run mtpm install", p.projectPath, id)
		}
		result.Path = dependency.Dev
		if err := p.allowDev(); err != nil {
			return err
		}
		dev, err := p.devPackage(ctx, id)
		if err != nil {
			return err
		}
		if err := checkDevDependencies(index, dev.Manifest); err != nil {
			return err
		}
		target, err := p.gameTarget()
		if err != nil {
			return err
		}
		quiet := s
		quiet.Output = nil
		pkg, err := quiet.installDev(p, proposedRuntimeTarget(target), dev)
		if err != nil {
			return err
		}
		if err := quiet.rejectLegacyMods(p.target.Root, replacedMods([]install.Package{pkg})); err != nil {
			return err
		}
		tx.InPlace = true
		updated, _, err := tx.Prepare([]install.Package{pkg}, nil, index)
		var busy *install.InUseError
		if errors.As(err, &busy) && archive.NativeName(busy.Path) {
			return fmt.Errorf("restart required: the game has %s loaded. Stop it, run mtpm install and start it again", busy.Path)
		}
		if err != nil {
			return err
		}
		result.Changed = tx.Changed()
		if len(result.Changed) == 0 && index.Dev[id] == dependency.Dev {
			return nil
		}
		file, err := indexFile(p.ownershipPath, updated)
		if err != nil {
			return err
		}
		installed, err := os.Stat(p.ownershipPath)
		if err != nil {
			return err
		}
		if err := tx.Commit([]install.MetadataFile{file}); err != nil {
			return err
		}
		// Doctor compares UE4SS.log with the time of the last install. After a
		// reload the game that is running needs no new start.
		return os.Chtimes(p.ownershipPath, installed.ModTime(), installed.ModTime())
	})
	if err != nil {
		return result, fmt.Errorf("%s: %w", id, err)
	}
	return result, nil
}

// checkDevDependencies refuses a change of what the mod needs: the game folder
// gets other mods only by an install.
func checkDevDependencies(index ownership.Index, pkg manifest.PackageManifest) error {
	for _, needed := range slices.Sorted(maps.Keys(pkg.Dependencies)) {
		if !slices.ContainsFunc(index.Claims, func(c ownership.Claim) bool { return c.Package == needed }) {
			return fmt.Errorf("restart required: the mod now needs %s. Stop the game, run mtpm install and start it again", needed)
		}
	}
	return nil
}

func sameFolder(a, b string) (bool, error) {
	first, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	second, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(first, second), nil
}
