package commands

import (
	"archive/zip"
	"bytes"
	"context"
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

func runtimeFixture(t *testing.T, hotReload bool) (Service, string) {
	t.Helper()
	svc, registry, project := newFixture(t)
	rewritePackages(t, registry, func(pkg *manifest.PackageManifest) { pkg.Engine.ModLoader = ">=1.0.0 <2.0.0" })
	svc.RuntimeFiles = func(context.Context, string, string, string) (map[string][]byte, error) {
		return map[string][]byte{"MotorTown/Binaries/Win64/version.dll": []byte("verified vendor fixture"), runtimePrefix + "UE4SS.dll": []byte("verified runtime fixture")}, nil
	}
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Runtime.HotReload = hotReload })
	return svc, project
}

// rewritePackages edits every fixture package manifest and attests the result.
func rewritePackages(t *testing.T, registry *fixtureRegistry, edit func(*manifest.PackageManifest)) {
	t.Helper()
	registry.mu.Lock()
	for _, rel := range registry.releases {
		var rootID, sigID int
		for _, a := range rel.Files {
			if a.Name == "release-manifest.json" {
				rootID = a.ID
			}
			if a.Name == "release-manifest.sigstore.json" {
				sigID = a.ID
			}
		}
		root, err := manifest.ParseRelease(registry.assets[rootID])
		if err != nil {
			t.Fatal(err)
		}
		for i, a := range root.Artifacts {
			var zipID int
			for _, asset := range rel.Files {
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
					edit(&pkg)
					// Not CanonicalPackage: tests also publish invalid manifests.
					data, err = toml.Marshal(pkg)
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
		registry.assets[sigID] = registry.sigstore.AttestManifest(raw)
	}
	registry.mu.Unlock()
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
	if lock.Runtime == nil || !lock.Runtime.HotReload || lock.Runtime.Version != runtime.Version || lock.Target.ModLoaderVersion != runtime.Version {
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
	for _, path := range []string{"MotorTown/Binaries/Win64/version.dll", runtimePrefix + "UE4SS.dll", runtimePrefix + "Mods/MTModHost/Scripts/dev.lua", "mtmod/runtime-index.json"} {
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

func TestRuntimeVersionFailsBeforeMutation(t *testing.T) {
	for _, hotReload := range []bool{false, true} {
		svc, project := runtimeFixture(t, hotReload)
		editRuntimeProfile(t, project, func(p *manifest.Project) { p.Target.ModLoaderVersion = "2.0.0" })
		before := mustRead(t, project)
		if err := addRuntimeFixture(t, svc, project); err == nil || !strings.Contains(err.Error(), "differs from bundled") {
			t.Fatalf("version mismatch accepted: %v", err)
		}
		if !bytes.Equal(before, mustRead(t, project)) {
			t.Fatal("failed add changed project")
		}
		if _, err := os.Stat(filepath.Dir(project) + "/MotorTown/Binaries/Win64/version.dll"); !os.IsNotExist(err) {
			t.Fatal("failed add wrote runtime")
		}
	}
}

// checkRuntimeInstall asserts the installed UE4SS switches, host files and pin.
func checkRuntimeInstall(t *testing.T, project string, hotReload bool) {
	t.Helper()
	dir := filepath.Dir(project)
	settings := mustRead(t, filepath.Join(dir, filepath.FromSlash(runtimePrefix+"UE4SS-settings.ini")))
	// UE4SS matches section and key names case-sensitively, so compare them exactly.
	values := map[string]string{}
	section := ""
	for _, line := range strings.Split(string(settings), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
		} else if key, value, ok := strings.Cut(line, "="); ok {
			values[section+"."+strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	for _, key := range []string{"General.EnableHotReloadSystem", "General.EnableAutoReloadingLuaMods", "General.EnableDebugKeyBindings", "Debug.ConsoleEnabled", "Debug.GuiConsoleEnabled", "Debug.GuiConsoleVisible"} {
		if values[key] != "0" {
			t.Fatalf("%s is not off:\n%s", key, settings)
		}
	}
	scripts := filepath.Join(dir, filepath.FromSlash(runtimePrefix+"Mods/MTModHost/Scripts"))
	for _, name := range []string{"dev.lua", "native-reload.lua"} {
		_, err := os.Stat(filepath.Join(scripts, name))
		if hotReload && err != nil || !hotReload && !os.IsNotExist(err) {
			t.Fatalf("hot_reload=%t has unexpected %s state: %v", hotReload, name, err)
		}
	}
	hostFiles, err := runtime.Files(hotReload)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mustRead(t, filepath.Join(scripts, "main.lua")), hostFiles["Mods/MTModHost/Scripts/main.lua"]) {
		t.Fatalf("hot_reload=%t entrypoint not installed", hotReload)
	}
	lock, err := lockfile.Decode(mustRead(t, strings.TrimSuffix(project, ".toml")+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	if lock.Runtime == nil || lock.Runtime.HotReload != hotReload {
		t.Fatalf("bad runtime pin %+v", lock.Runtime)
	}
}

func TestRuntimeInstallWithoutHotReload(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	var out bytes.Buffer
	svc.Output = &out
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	checkRuntimeInstall(t, project, false)
	for _, want := range []string{"Hot reload is off", "disabled by configuration", "reload code remains in the DLL"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("install output lacks %q: %s", want, out.String())
		}
	}
	if err := svc.Install(t.Context(), project, true); err != nil {
		t.Fatal(err)
	}
	// Turning an owned switch on by hand is reported, not silently accepted.
	settings := filepath.Join(filepath.Dir(project), filepath.FromSlash(runtimePrefix+"UE4SS-settings.ini"))
	edited := bytes.Replace(mustRead(t, settings), []byte("EnableHotReloadSystem= 0"), []byte("EnableHotReloadSystem= 1"), 1)
	if err := os.WriteFile(settings, edited, 0644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Install(t.Context(), project, false); err == nil || !strings.Contains(err.Error(), "modified setting") {
		t.Fatalf("hand-enabled reload accepted: %v", err)
	}
}

func TestRuntimeTogglesHotReload(t *testing.T) {
	for _, first := range []bool{true, false} {
		t.Run(map[bool]string{true: "starting on", false: "starting off"}[first], func(t *testing.T) {
			svc, project := runtimeFixture(t, first)
			if err := addRuntimeFixture(t, svc, project); err != nil {
				t.Fatal(err)
			}
			for _, next := range []bool{!first, first} {
				editRuntimeProfile(t, project, func(p *manifest.Project) { p.Runtime.HotReload = next })
				if err := svc.Install(t.Context(), project, true); err == nil {
					t.Fatal("locked install changed hot_reload")
				}
				if err := svc.Install(t.Context(), project, false); err != nil {
					t.Fatal(err)
				}
				checkRuntimeInstall(t, project, next)
			}
		})
	}
}

func TestRuntimeCorrectsMiscasedSettings(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	settings := filepath.Join(filepath.Dir(project), filepath.FromSlash(runtimePrefix+"UE4SS-settings.ini"))
	if err := os.MkdirAll(filepath.Dir(settings), 0755); err != nil {
		t.Fatal(err)
	}
	// UE4SS would ignore all of these and open its consoles.
	if err := os.WriteFile(settings, []byte("[debug]\r\nconsoleenabled = 0\r\nGUICONSOLEENABLED = 1\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	checkRuntimeInstall(t, project, false)
}

func TestRuntimeRefusesDebugMods(t *testing.T) {
	for name, file := range map[string]struct {
		path, content string
		hotReload     bool
	}{
		"mods.txt":    {path: "Mods/mods.txt", content: "\ufeffConsoleEnablerMod : 1\r\n"},
		"enabled.txt": {path: "Mods/Keybinds/enabled.txt", hotReload: true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, project := runtimeFixture(t, file.hotReload)
			dir := filepath.Dir(project)
			target := filepath.Join(dir, filepath.FromSlash(runtimePrefix+file.path))
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(file.content), 0600); err != nil {
				t.Fatal(err)
			}
			if err := addRuntimeFixture(t, svc, project); err == nil || !strings.Contains(err.Error(), "built-in mod") {
				t.Fatalf("debug mod accepted: %v", err)
			}
			if _, err := os.Stat(dir + "/MotorTown/Binaries/Win64/version.dll"); !os.IsNotExist(err) {
				t.Fatal("failed add wrote runtime")
			}
		})
	}
}

func TestRuntimeRejectsRemovedSettings(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	lockPath := strings.TrimSuffix(project, ".toml") + ".lock"
	original, lock := mustRead(t, project), mustRead(t, lockPath)
	for _, value := range []string{"true", "false"} {
		data := bytes.Replace(original, []byte("[runtime]"), []byte("[runtime]\ndev = "+value), 1)
		if bytes.Equal(data, original) {
			data = append(bytes.Clone(original), []byte("\n[runtime]\ndev = "+value+"\n")...)
		}
		if err := os.WriteFile(project, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := svc.Install(t.Context(), project, false); err == nil || !strings.Contains(err.Error(), "hot_reload") {
			t.Fatalf("dev = %s: %v", value, err)
		}
	}
	if err := os.WriteFile(project, original, 0600); err != nil {
		t.Fatal(err)
	}
	old := bytes.Replace(lock, []byte("hot_reload = false"), []byte("flavor = 'dev'"), 1)
	if err := os.WriteFile(lockPath, old, 0600); err != nil {
		t.Fatal(err)
	}
	if err := svc.Install(t.Context(), project, false); err == nil || !strings.Contains(err.Error(), "delete the lockfile") {
		t.Fatalf("old lock: %v", err)
	}
	// The advice in that message has to work on the existing installation.
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if err := svc.Install(t.Context(), project, false); err != nil {
		t.Fatal(err)
	}
	checkRuntimeInstall(t, project, false)
}

func TestRuntimeInstallFromPinnedArchive(t *testing.T) {
	archive := os.Getenv("MTMOD_UE4SS_TEST_ARCHIVE")
	if archive == "" {
		t.Skip("set MTMOD_UE4SS_TEST_ARCHIVE to the pinned official UE4SS archive")
	}
	t.Setenv("MTMOD_UE4SS_ARCHIVE", archive)
	svc, project := runtimeFixture(t, false)
	svc.RuntimeFiles = nil
	net := observe(t, &svc)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	checkRuntimeInstall(t, project, false)
	expectOffline(t, svc, net, project)
	dir := filepath.Dir(project)
	if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(runtimePrefix+"UE4SS.dll"))); err != nil || info.Size() != 20713984 {
		t.Fatalf("pinned DLL not installed: %v", err)
	}
	mods, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(runtimePrefix+"Mods")))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range mods {
		if entry.Name() != "MTModHost" && entry.Name() != "mods.txt" {
			t.Fatalf("unexpected UE4SS mod installed: %s", entry.Name())
		}
	}
}

func TestRuntimeProtectsForeignAndModifiedFiles(t *testing.T) {
	for _, foreign := range []bool{true, false} {
		t.Run(map[bool]string{true: "foreign", false: "modified"}[foreign], func(t *testing.T) {
			svc, project := runtimeFixture(t, true)
			dir := filepath.Dir(project)
			target := dir + "/MotorTown/Binaries/Win64/version.dll"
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
	result.packages[1].Archive.Manifest.Dependencies = map[string]string{"z.dependency": "1.0.0"}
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
	if string(raw) != "{\"version\":1,\"target\":\"dedicated\",\"mods\":[\"z.dependency\",\"a.dependent\"],\"dependencies\":{\"a.dependent\":[\"z.dependency\"]}}\n" {
		t.Fatalf("dependency order lost: %s", raw)
	}
	control, err := reader.Open("mtmod/control/.keep")
	if err != nil {
		t.Fatal("first startup control directory is missing")
	}
	control.Close()
}
