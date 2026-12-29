package commands

import (
	"archive/zip"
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

const runtimePackageID = "mtmod.runtime"
const runtimePrefix = "MotorTown/Binaries/Win64/ue4ss/"

func proposedRuntimeTarget(target manifest.Target) manifest.Target {
	if target.ModLoaderVersion == "" {
		target.ModLoaderVersion = runtime.Version
	}
	return target
}

func (s Service) resolveRuntime(ctx context.Context, p *profile, locked, needed bool, result *resolution) error {
	if !needed {
		if locked && p.lock.Runtime != nil {
			return errors.New("locked runtime has no requesting package")
		}
		result.lock.Runtime = nil
		return nil
	}
	flavor := "prod"
	if p.project.Runtime.Dev {
		flavor = "dev"
	}
	if flavor == "prod" {
		return errors.New("production runtime is unavailable: stock UE4SS includes reload and development APIs; no verified reload-free runtime artifact is configured. Set [runtime] dev = true only when you want the development runtime")
	}
	if locked && (p.lock.Runtime == nil || p.lock.Runtime.Version != runtime.Version || p.lock.Runtime.Protocol != runtime.Protocol || p.lock.Runtime.Flavor != flavor || p.lock.Target.ModLoaderVersion != runtime.Version) {
		return errors.New("bundled runtime version, protocol or flavor differs from lock; regenerate the lock with install")
	}
	registrationPath, err := ownership.SafePath(p.target.Root, runtimePrefix+"Mods/mods.txt")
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
				return fmt.Errorf("existing MTModHost registration in %s conflicts with required MTModHost : 1; resolve that operator setting first", filepath.ToSlash(registrationPath))
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	provider := s.RuntimeFiles
	if provider == nil {
		provider = runtimevendor.Files
	}
	files, err := provider(ctx, flavor, p.target.Root, os.Getenv("MTMOD_UE4SS_ARCHIVE"))
	if err != nil {
		return err
	}
	// The provider may reuse internal maps; never mutate it while adding the host.
	files = maps.Clone(files)
	host, err := runtime.Files(flavor)
	if err != nil {
		return err
	}
	for name, data := range host {
		files[runtimePrefix+name] = data
	}
	var mods []string
	for _, pkg := range result.packages {
		if pkg.Archive.Manifest.ID == runtimePackageID {
			return errors.New("package ID mtmod.runtime is reserved for the shared runtime")
		}
		if pkg.Archive.Manifest.Engine.ModLoader != "" {
			mods = append(mods, pkg.Archive.Manifest.ID)
		}
	}
	index, err := json.Marshal(struct {
		Version int      `json:"version"`
		Mods    []string `json:"mods"`
	}{1, mods})
	if err != nil {
		return err
	}
	files["mtmod/runtime-index.json"] = append(index, '\n')
	files["mtmod/control/.keep"] = []byte{}
	owned, err := loadIndex(p)
	if err != nil {
		return err
	}
	ownedFiles := make(map[string]bool)
	for _, claim := range owned.Claims {
		if claim.Package == runtimePackageID && claim.Kind == ownership.File {
			ownedFiles[claim.Path] = true
		}
	}
	for name := range files {
		target, err := ownership.SafePath(p.target.Root, name)
		if err != nil {
			return err
		}
		if _, err = os.Lstat(target); err == nil && !ownedFiles[name] {
			return fmt.Errorf("runtime path %s belongs to an unmanaged installation; move that existing installation aside before mtpm installs its owned runtime", name)
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	// Shared operator files are merged through owned entries, never overwritten.
	delete(files, runtimePrefix+"Mods/mods.txt")
	delete(files, runtimePrefix+"UE4SS-settings.ini")
	files["runtime-config/mods.txt"] = []byte("MTModHost : 1\n")
	files["runtime-config/settings.ini"] = []byte("[General]\nEnableHotReloadSystem = 0\nEnableAutoReloadingLuaMods = 0\n[Debug]\nConsoleEnabled = 0\nGuiConsoleEnabled = 0\nGuiConsoleVisible = 0\n")
	mappings := []manifest.ManagedPath{
		{Source: "runtime-config/mods.txt", Target: runtimePrefix + "Mods/mods.txt", Strategy: "owned-lines", Lines: []string{"MTModHost : 1"}},
		{Source: "runtime-config/settings.ini", Target: runtimePrefix + "UE4SS-settings.ini", Strategy: "ini-keys", Keys: []string{"General.EnableHotReloadSystem", "General.EnableAutoReloadingLuaMods", "Debug.ConsoleEnabled", "Debug.GuiConsoleEnabled", "Debug.GuiConsoleVisible"}},
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if strings.HasPrefix(name, "runtime-config/") {
			continue
		}
		if err := manifest.ValidateRelativePath(name); err != nil {
			return err
		}
		mappings = append(mappings, manifest.ManagedPath{Source: name, Target: name, Strategy: "file"})
	}
	pkg := manifest.PackageManifest{Schema: "motortown/package/v1", ID: runtimePackageID, Version: runtime.Version, Engine: manifest.Engine{Game: p.project.Target.Game}, ManagedPaths: mappings}
	raw, err := manifest.CanonicalPackage(pkg)
	if err != nil {
		return err
	}
	files["meta/mod.toml"] = raw
	archive, err := os.CreateTemp("", "mtpm-runtime-*.zip")
	if err != nil {
		return err
	}
	filename := archive.Name()
	ok := false
	defer func() {
		archive.Close()
		if !ok {
			os.Remove(filename)
		}
	}()
	writer := zip.NewWriter(archive)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		header := &zip.FileHeader{Name: name, Method: zip.Store}
		header.SetMode(0644)
		header.SetModTime(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC))
		entry, err := writer.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err = entry.Write(files[name]); err != nil {
			return err
		}
	}
	if err = writer.Close(); err != nil {
		return err
	}
	if err = archive.Close(); err != nil {
		return err
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return err
	}
	digest := manifest.SHA256(data)
	pin := &manifest.LockedRuntime{Version: runtime.Version, Protocol: runtime.Protocol, Flavor: flavor, SHA256: digest, VendorVersion: runtimevendor.Version, VendorSHA256: runtimevendor.ArchiveSHA256}
	if locked && *p.lock.Runtime != *pin {
		return fmt.Errorf("bundled runtime files or pinned UE4SS archive differ from lock; regenerate the lock with install")
	}
	verified, err := install.VerifyArchive(filename, manifest.ReleaseArtifact{PackageID: pkg.ID, Version: pkg.Version, Asset: "runtime.zip", ManifestPath: "meta/mod.toml", PackageManifestSize: int64(len(raw)), PackageManifestSHA256: manifest.SHA256(raw), ArchiveSize: int64(len(data)), ArchiveSHA256: digest})
	if err != nil {
		return err
	}
	result.runtimeArchive = filename
	result.packages = append(result.packages, install.Package{Archive: verified})
	result.lock.Runtime = pin
	ok = true
	return nil
}
