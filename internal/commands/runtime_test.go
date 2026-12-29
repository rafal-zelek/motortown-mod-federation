package commands

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/runtime"
)

func runtimeFixture(t *testing.T, dev bool) (Service, string) {
	t.Helper()
	svc, registry, project := newFixture(t)
	registry.mu.Lock()
	for _, rel := range registry.releases {
		var rootID, sigID int
		for _, a := range rel.Assets {
			if a.Name == "release-manifest.json" {
				rootID = a.ID
			}
			if a.Name == "release-manifest.sig" {
				sigID = a.ID
			}
		}
		root, err := manifest.ParseRelease(registry.assets[rootID])
		if err != nil {
			t.Fatal(err)
		}
		for i, a := range root.Artifacts {
			var zipID int
			for _, asset := range rel.Assets {
				if asset.Name == a.Asset {
					zipID = asset.ID
				}
			}
			old, err := zip.NewReader(bytes.NewReader(registry.assets[zipID]), int64(len(registry.assets[zipID])))
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			writer := zip.NewWriter(&buf)
			for _, entry := range old.File {
				reader, err := entry.Open()
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(reader)
				reader.Close()
				if err != nil {
					t.Fatal(err)
				}
				if entry.Name == a.ManifestPath {
					pkg, err := manifest.ParsePackage(data)
					if err != nil {
						t.Fatal(err)
					}
					pkg.Engine.ModLoader = ">=1.0.0 <2.0.0"
					data, err = manifest.CanonicalPackage(pkg)
					if err != nil {
						t.Fatal(err)
					}
					root.Artifacts[i].PackageManifestSHA256 = manifest.SHA256(data)
					root.Artifacts[i].PackageManifestSize = int64(len(data))
				}
				w, err := writer.Create(entry.Name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = w.Write(data); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			registry.assets[zipID] = buf.Bytes()
			root.Artifacts[i].ArchiveSHA256 = manifest.SHA256(buf.Bytes())
			root.Artifacts[i].ArchiveSize = int64(buf.Len())
		}
		raw, err := manifest.CanonicalRelease(root)
		if err != nil {
			t.Fatal(err)
		}
		registry.assets[rootID] = raw
		registry.assets[sigID] = ed25519.Sign(ed25519.NewKeyFromSeed(make([]byte, 32)), raw)
	}
	registry.mu.Unlock()
	svc.RuntimeFiles = func(context.Context, string, string, string) (map[string][]byte, error) {
		return map[string][]byte{"MotorTown/Binaries/Win64/dwmapi.dll": []byte("verified vendor fixture"), runtimePrefix + "UE4SS.dll": []byte("verified runtime fixture")}, nil
	}
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Runtime.Dev = dev })
	return svc, project
}
func editRuntimeProfile(t *testing.T, path string, edit func(*manifest.Project)) {
	t.Helper()
	p, err := manifest.ParseProject(mustRead(t, path))
	if err != nil {
		t.Fatal(err)
	}
	edit(&p)
	raw, err := toml.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}
func addRuntimeFixture(t *testing.T, svc Service, project string) error {
	t.Helper()
	return svc.Add(t.Context(), project, resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}, Overrides{})
}

func TestRuntimeOwnedInstallLockedAndRemove(t *testing.T) {
	svc, project := runtimeFixture(t, true)
	dir := filepath.Dir(project)
	settings := filepath.Join(dir, filepath.FromSlash(runtimePrefix+"UE4SS-settings.ini"))
	mods := filepath.Join(dir, filepath.FromSlash(runtimePrefix+"Mods/mods.txt"))
	if err := os.MkdirAll(filepath.Dir(mods), 0755); err != nil {
		t.Fatal(err)
	}
	beforeSettings := []byte("[General]\nOther = unchanged\nEnableHotReloadSystem = 1\n[Debug]\nConsoleEnabled = 1\n")
	beforeMods := []byte("ForeignMod : 1\n")
	if err := os.WriteFile(settings, beforeSettings, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mods, beforeMods, 0600); err != nil {
		t.Fatal(err)
	}
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	lockPath := strings.TrimSuffix(project, ".toml") + ".lock"
	lock, err := lockfile.Decode(mustRead(t, lockPath))
	if err != nil {
		t.Fatal(err)
	}
	if lock.Runtime == nil || lock.Runtime.Flavor != "dev" || lock.Runtime.Version != runtime.Version || lock.Target.ModLoaderVersion != runtime.Version {
		t.Fatalf("bad runtime pin %+v", lock)
	}
	index, err := ownership.Load(dir + "/.mtpm/ownership.json")
	if err != nil {
		t.Fatal(err)
	}
	runtimeClaims := 0
	for _, claim := range index.Claims {
		if claim.Package == runtimePackageID {
			runtimeClaims++
		}
	}
	if runtimeClaims < 8 {
		t.Fatalf("runtime files lack ownership: %d", runtimeClaims)
	}
	if !strings.Contains(string(mustRead(t, settings)), "Other = unchanged") || !strings.Contains(string(mustRead(t, mods)), "ForeignMod : 1") {
		t.Fatal("foreign settings changed")
	}
	if err = svc.Install(t.Context(), project, true); err != nil {
		t.Fatal(err)
	}
	old := mustRead(t, lockPath)
	lock.Runtime.SHA256 = strings.Repeat("a", 64)
	bad, err := lockfile.Encode(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(lockPath, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if err = svc.Install(t.Context(), project, true); err == nil || !strings.Contains(err.Error(), "differ from lock") {
		t.Fatalf("runtime mismatch accepted: %v", err)
	}
	if err = os.WriteFile(lockPath, old, 0600); err != nil {
		t.Fatal(err)
	}
	if err = svc.Remove(t.Context(), project, fixtureID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"MotorTown/Binaries/Win64/dwmapi.dll", runtimePrefix + "UE4SS.dll", runtimePrefix + "Mods/MTModHost/Scripts/dev.lua", "mtmod/runtime-index.json"} {
		if _, err = os.Stat(filepath.Join(dir, filepath.FromSlash(path))); !os.IsNotExist(err) {
			t.Fatalf("runtime file survived removal: %s (%v)", path, err)
		}
	}
	if !bytes.Equal(mustRead(t, mods), beforeMods) {
		t.Fatal("foreign registration changed")
	}
	settingsAfter := string(mustRead(t, settings))
	if !strings.Contains(settingsAfter, "EnableHotReloadSystem = 1") || !strings.Contains(settingsAfter, "ConsoleEnabled = 1") || !strings.Contains(settingsAfter, "Other = unchanged") {
		t.Fatalf("foreign settings not restored: %s", settingsAfter)
	}
}

func TestRuntimeProductionAndVersionFailBeforeMutation(t *testing.T) {
	for _, test := range []struct {
		name    string
		dev     bool
		version string
		want    string
	}{{"production", false, "", "production runtime"}, {"version", true, "2.0.0", "differs from bundled"}} {
		t.Run(test.name, func(t *testing.T) {
			svc, project := runtimeFixture(t, test.dev)
			if test.version != "" {
				editRuntimeProfile(t, project, func(p *manifest.Project) { p.Target.ModLoaderVersion = test.version })
			}
			before := mustRead(t, project)
			if err := addRuntimeFixture(t, svc, project); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q got %v", test.want, err)
			}
			if !bytes.Equal(before, mustRead(t, project)) {
				t.Fatal("failed add changed project")
			}
			if _, err := os.Stat(filepath.Dir(project) + "/MotorTown/Binaries/Win64/dwmapi.dll"); !os.IsNotExist(err) {
				t.Fatal("failed add wrote runtime")
			}
		})
	}
}
func TestRuntimeProtectsForeignAndModifiedFiles(t *testing.T) {
	for _, foreign := range []bool{true, false} {
		t.Run(map[bool]string{true: "foreign", false: "modified"}[foreign], func(t *testing.T) {
			svc, project := runtimeFixture(t, true)
			dir := filepath.Dir(project)
			target := dir + "/MotorTown/Binaries/Win64/dwmapi.dll"
			if foreign {
				if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := addRuntimeFixture(t, svc, project); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(target, []byte("operator bytes"), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			if foreign {
				err = addRuntimeFixture(t, svc, project)
			} else {
				err = svc.Install(t.Context(), project, true)
			}
			if err == nil || (!strings.Contains(err.Error(), "unowned") && !strings.Contains(err.Error(), "unmanaged")) {
				t.Fatalf("unsafe overwrite accepted: %v", err)
			}
			if string(mustRead(t, target)) != "operator bytes" {
				t.Fatal("operator file changed")
			}
		})
	}
}

func TestRuntimeDevToUnavailableProdPreservesInstallation(t *testing.T) {
	svc, project := runtimeFixture(t, true)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	lockPath := strings.TrimSuffix(project, ".toml") + ".lock"
	beforeLock := mustRead(t, lockPath)
	hostPath := filepath.Join(filepath.Dir(project), filepath.FromSlash(runtimePrefix+"Mods/MTModHost/Scripts/dev.lua"))
	beforeHost := mustRead(t, hostPath)
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Runtime.Dev = false })
	if err := svc.Install(t.Context(), project, false); err == nil || !strings.Contains(err.Error(), "production runtime") {
		t.Fatalf("invalid production switch: %v", err)
	}
	if !bytes.Equal(beforeLock, mustRead(t, lockPath)) || !bytes.Equal(beforeHost, mustRead(t, hostPath)) {
		t.Fatal("failed flavor switch changed installed runtime")
	}
}

func TestRuntimeIndexRetainsResolvedDependencyOrder(t *testing.T) {
	svc, project := runtimeFixture(t, true)
	p, err := svc.readProfile(project, false)
	if err != nil {
		t.Fatal(err)
	}
	result := resolution{}
	for _, id := range []string{"z.dependency", "a.dependent"} {
		result.packages = append(result.packages, install.Package{Archive: install.VerifiedArchive{Manifest: manifest.PackageManifest{ID: id, Engine: manifest.Engine{ModLoader: "1.x"}}}})
	}
	if err := svc.resolveRuntime(t.Context(), &p, false, true, &result); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(result.runtimeArchive)
	reader, err := zip.OpenReader(result.runtimeArchive)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	file, err := reader.Open("mtmod/runtime-index.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	raw, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{\"version\":1,\"mods\":[\"z.dependency\",\"a.dependent\"]}\n" {
		t.Fatalf("dependency order lost: %s", raw)
	}
	control, err := reader.Open("mtmod/control/.keep")
	if err != nil {
		t.Fatal("first startup control directory is missing")
	}
	control.Close()
}
