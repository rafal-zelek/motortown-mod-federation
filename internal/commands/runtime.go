package commands

import (
	"archive/zip"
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
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/runtimevendor"
	"github.com/rafal-zelek/motortown-mod-federation/runtime"
)

// ConflictError refuses to install UE4SS next to files of another mod loader.
// Files are relative to the game root.
type ConflictError struct {
	Files []string
	text  string
}

func (e *ConflictError) Error() string { return e.text }

const runtimeIndexPath = "mtmod/runtime-index.json"
const runtimePackageID = "mtmod.runtime"
const runtimePrefix = "MotorTown/Binaries/Win64/ue4ss/"

// Built-in UE4SS mods that add a console, or cheat or dump commands. mtpm never
// installs them; an operator may have added them by hand. BPModLoaderMod is
// allowed: it is the ordinary way to load Blueprint mods.
var debugMods = []string{"CheatManagerEnablerMod", "ConsoleCommandsMod", "ConsoleEnablerMod", "Keybinds"}

// modsTxtLines returns the numbers of the mods.txt lines that start mod.
func modsTxtLines(registrations []byte, mod string) []int {
	var numbers []int
	for i, line := range strings.Split(strings.TrimPrefix(string(registrations), "\ufeff"), "\n") {
		// UE4SS skips lines containing ';' and ignores spaces.
		if strings.Contains(line, ";") {
			continue
		}
		fields := strings.Split(strings.ReplaceAll(strings.TrimSpace(line), " ", ""), ":")
		if len(fields) > 1 && strings.EqualFold(fields[0], mod) && strings.HasPrefix(fields[len(fields)-1], "1") {
			numbers = append(numbers, i+1)
		}
	}
	return numbers
}

func proposedRuntimeTarget(target manifest.Target) manifest.Target {
	if target.ModLoaderVersion == "" {
		target.ModLoaderVersion = runtime.Version
	}
	return target
}

// runtimeMods lists the packages the Lua host starts, in the resolved order.
func runtimeMods(packages []install.Package) []string {
	var mods []string
	for _, pkg := range packages {
		if pkg.Archive.Manifest.Engine.ModLoader != "" {
			mods = append(mods, pkg.Archive.Manifest.ID)
		}
	}
	return mods
}

// runtimeDependencies maps each runtime mod to the runtime mods it needs, also
// through packages the host does not start.
func runtimeDependencies(packages []install.Package) map[string][]string {
	needs := make(map[string][]string, len(packages))
	for _, pkg := range packages {
		needs[pkg.Archive.Manifest.ID] = slices.Sorted(maps.Keys(pkg.Archive.Manifest.Dependencies))
	}
	return runtimeNeeds(runtimeMods(packages), needs)
}

// runtimeNeeds is runtimeDependencies for the sorted dependencies of each
// package.
func runtimeNeeds(mods []string, needs map[string][]string) map[string][]string {
	result := make(map[string][]string)
	for _, mod := range mods {
		seen := make(map[string]bool)
		var visit func(string)
		visit = func(id string) {
			for _, dependency := range needs[id] {
				if seen[dependency] {
					continue
				}
				seen[dependency] = true
				if slices.Contains(mods, dependency) {
					result[mod] = append(result[mod], dependency)
				} else {
					visit(dependency)
				}
			}
		}
		visit(mod)
	}
	return result
}

// rejectHostConflict refuses an operator mods.txt line that keeps the Lua host
// from starting.
func rejectHostConflict(root string) error {
	registrationPath, err := ownership.SafePath(root, runtimePrefix+"Mods/mods.txt")
	if err != nil {
		return err
	}
	if info, err := os.Stat(registrationPath); err == nil && (!info.Mode().IsRegular() || info.Size() > 1<<20) {
		return errors.New("runtime mods.txt must be a regular file no larger than 1 MiB")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if existing, err := os.ReadFile(registrationPath); err == nil {
		for _, line := range strings.Split(string(existing), "\n") {
			name, value, ok := strings.Cut(strings.TrimSpace(line), ":")
			if ok && strings.EqualFold(strings.TrimSpace(name), "MTModHost") && strings.TrimSpace(value) != "1" {
				return &ConflictError{[]string{runtimePrefix + "Mods/mods.txt"}, fmt.Sprintf("existing MTModHost registration in %s conflicts with required MTModHost : 1; resolve that operator setting first", filepath.ToSlash(registrationPath))}
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s Service) resolveRuntime(ctx context.Context, p *profile, locked, needed bool, result *resolution) error {
	if !needed {
		if locked && p.lock.Runtime != nil {
			return errors.New("locked runtime has no requesting package")
		}
		result.lock.Runtime = nil
		return nil
	}
	hotReload := p.project.Runtime.HotReload
	if locked && (p.lock.Runtime == nil || p.lock.Runtime.Version != runtime.Version || p.lock.Runtime.Protocol != runtime.Protocol || p.lock.Runtime.HotReload != hotReload || p.lock.Target.ModLoaderVersion != runtime.Version) {
		return errors.New("bundled runtime version, protocol or hot_reload setting differs from lock; regenerate the lock with install")
	}
	built, err := s.buildRuntime(ctx, p, runtimeMods(result.packages), runtimeDependencies(result.packages))
	if err != nil {
		return err
	}
	// FilesSHA256 is added from the prepared install, after this comparison.
	var locks manifest.LockedRuntime
	if locked {
		locks = *p.lock.Runtime
		locks.FilesSHA256 = ""
	}
	if locked && locks != built.pin {
		return fmt.Errorf("bundled runtime files or pinned UE4SS archive differ from lock: the lock is from another mtpm version. This folder gets %s. Run mtpm install without --locked once, and keep the new lock", built.loader)
	}
	result.runtimeData = built.data
	result.packages = append(result.packages, built.pkg)
	result.lock.Runtime = &built.pin
	if hotReload {
		s.printf("Hot reload is on (runtime.hot_reload = true): the host accepts local mtmod reload requests. UE4SS %s consoles and its own reload triggers stay disabled. Mods run with the game's full privileges.\n", runtimevendor.Version)
	} else {
		s.printf("Hot reload is off (runtime.hot_reload = false): official UE4SS %s with its reload triggers and consoles disabled by configuration. The reload code remains in the DLL, and mods run with the game's full privileges.\n", runtimevendor.Version)
	}
	return nil
}

// builtRuntime is the package of UE4SS and the Lua host for one set of mods.
type builtRuntime struct {
	pkg    install.Package
	pin    manifest.LockedRuntime
	data   []byte
	loader string
}

// runtimeIndex is the file that tells the Lua host which mods to start.
func (p *profile) runtimeIndex(mods []string, dependencies map[string][]string) ([]byte, error) {
	data, err := json.Marshal(struct {
		Version      int                 `json:"version"`
		Target       string              `json:"target"`
		Mods         []string            `json:"mods"`
		Dependencies map[string][]string `json:"dependencies,omitempty"`
	}{1, p.project.Target.Kind(), mods, dependencies})
	return append(data, '\n'), err
}

// buildRuntime checks that the target can take the shared runtime and packs it.
// It writes nothing.
func (s Service) buildRuntime(ctx context.Context, p *profile, mods []string, dependencies map[string][]string) (*builtRuntime, error) {
	hotReload := p.project.Runtime.HotReload
	if slices.Contains(mods, runtimePackageID) {
		return nil, errors.New("package ID mtmod.runtime is reserved for the shared runtime")
	}
	if err := rejectHostConflict(p.target.Root); err != nil {
		return nil, err
	}
	if err := rejectDebugMods(p.target.Root); err != nil {
		return nil, err
	}
	provider := s.RuntimeFiles
	if provider == nil {
		provider = runtimevendor.Files
	}
	files, err := provider(ctx, p.project.Target.Kind(), p.target.Root, os.Getenv("MTMOD_UE4SS_ARCHIVE"))
	if err != nil {
		return nil, err
	}
	if err := p.checkProgram(files); err != nil {
		return nil, err
	}
	if program, err := p.program(); err != nil {
		return nil, err
	} else if present, err := program.Present(p.target.Root); err != nil {
		return nil, err
	} else if !present {
		s.printf("WARNING: %s is not in this folder, so nothing checked that it can start UE4SS\n", program.Path)
	}
	// The provider may reuse internal maps; never mutate it while adding the host.
	files = maps.Clone(files)
	host, err := runtime.Files(hotReload)
	if err != nil {
		return nil, err
	}
	for name, data := range host {
		files[runtimePrefix+name] = data
	}
	index, err := p.runtimeIndex(mods, dependencies)
	if err != nil {
		return nil, err
	}
	files[runtimeIndexPath] = index
	files["mtmod/control/.keep"] = []byte{}
	owned, err := loadIndex(p)
	if err != nil {
		return nil, err
	}
	ownedFiles := make(map[string]bool)
	for _, claim := range owned.Claims {
		if claim.Package == runtimePackageID && claim.Kind == ownership.File {
			ownedFiles[claim.Path] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		target, err := ownership.SafePath(p.target.Root, name)
		if err != nil {
			return nil, err
		}
		if _, err = os.Lstat(target); err == nil && !ownedFiles[name] {
			return nil, &ConflictError{[]string{name}, fmt.Sprintf("runtime path %s belongs to an unmanaged installation; move that existing installation aside before mtpm installs its owned runtime", name)}
		} else if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	// Shared operator files are merged through owned entries, never overwritten.
	delete(files, runtimePrefix+"Mods/mods.txt")
	delete(files, runtimePrefix+"UE4SS-settings.ini")
	files["runtime-config/mods.txt"] = []byte("MTModHost : 1\n")
	// UE4SS's own reload stays off with either hot_reload value: reload goes
	// through the host. UE4SS 4.0.0 opens both consoles when the Debug keys are
	// absent, so every switch is written explicitly.
	files["runtime-config/settings.ini"] = []byte("[General]\nEnableHotReloadSystem = 0\nEnableAutoReloadingLuaMods = 0\nEnableDebugKeyBindings = 0\n[Debug]\nConsoleEnabled = 0\nGuiConsoleEnabled = 0\nGuiConsoleVisible = 0\n")
	mappings := []manifest.ManagedPath{
		{Source: "runtime-config/mods.txt", Target: runtimePrefix + "Mods/mods.txt", Strategy: "owned-lines", Lines: []string{"MTModHost : 1"}},
		{Source: "runtime-config/settings.ini", Target: runtimePrefix + "UE4SS-settings.ini", Strategy: "ini-keys", Keys: []string{"General.EnableHotReloadSystem", "General.EnableAutoReloadingLuaMods", "General.EnableDebugKeyBindings", "Debug.ConsoleEnabled", "Debug.GuiConsoleEnabled", "Debug.GuiConsoleVisible"}},
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if strings.HasPrefix(name, "runtime-config/") {
			continue
		}
		if err := manifest.ValidateRelativePath(name); err != nil {
			return nil, err
		}
		mappings = append(mappings, manifest.ManagedPath{Source: name, Target: name, Strategy: "file"})
	}
	pkg := manifest.PackageManifest{Schema: "motortown/package/v1", ID: runtimePackageID, Version: runtime.Version, Engine: manifest.Engine{Game: p.project.Target.Game}, ManagedPaths: mappings}
	raw, err := manifest.CanonicalPackage(pkg)
	if err != nil {
		return nil, err
	}
	files["meta/mod.toml"] = raw
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		header := &zip.FileHeader{Name: name, Method: zip.Store}
		header.SetMode(0644)
		header.SetModTime(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC))
		entry, err := writer.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err = entry.Write(files[name]); err != nil {
			return nil, err
		}
	}
	if err = writer.Close(); err != nil {
		return nil, err
	}
	data := archive.Bytes()
	digest := manifest.SHA256(data)
	verified, err := install.VerifyArchiveData(data, manifest.ReleaseArtifact{PackageID: pkg.ID, Version: pkg.Version, Asset: "runtime.zip", ManifestPath: "meta/mod.toml", PackageManifestSize: int64(len(raw)), PackageManifestSHA256: manifest.SHA256(raw), ArchiveSize: int64(len(data)), ArchiveSHA256: digest})
	if err != nil {
		return nil, err
	}
	return &builtRuntime{
		pkg: install.Package{Archive: verified, Runtime: true}, data: data, loader: loaderDLL(slices.Collect(maps.Keys(files))),
		pin: manifest.LockedRuntime{Version: runtime.Version, Protocol: runtime.Protocol, HotReload: hotReload, SHA256: digest, VendorVersion: runtimevendor.Version, VendorSHA256: runtimevendor.ArchiveSHA256},
	}, nil
}
