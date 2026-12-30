package commands

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe/exetest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

const devMain = "mtmod/mods/" + fixtureID + "/Scripts/main.lua"

func modTable(header, id, target string) string {
	prefix := ""
	if header == "[[mods]]" {
		prefix = "mods."
	}
	version := ""
	if prefix == "" {
		version = "version = \"0.1.0\"\nrepository = \"you/demo\"\n"
	}
	return header + "\nid = \"" + id + "\"\nname = \"Demo\"\ntarget = " + target + "\n" + version +
		"[" + prefix + "compatibility]\nmod_loader = \"1.x\"\n[" + prefix + "entrypoints]\nlua = \"Scripts/main.lua\"\n"
}

// workingCopy is a repository of an author, without Git and without a release.
func workingCopy(t *testing.T) string {
	t.Helper()
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "creator-release.toml"), modTable("[mod]", fixtureID, `"dedicated"`)+
		"[features]\nstartup = { type = \"boolean\", default = false }\n[config]\nmessage = { type = \"string\", default = \"hi\" }\n")
	writeFile(t, filepath.Join(repo, "mod/Scripts/main.lua"), "-- one")
	return repo
}

func devFixture(t *testing.T) (Service, string, string, *bytes.Buffer) {
	t.Helper()
	svc, project := runtimeFixture(t, true)
	out := new(bytes.Buffer)
	svc.Output = out
	return svc, project, workingCopy(t), out
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func noDrift(t *testing.T, project string) ownership.Index {
	t.Helper()
	root := filepath.Dir(project)
	index, err := ownership.Load(filepath.Join(root, ".mtpm/ownership.json"))
	check(t, err)
	drift, err := ownership.Drift(root, index)
	if err != nil || len(drift) > 0 {
		t.Fatalf("drift %v, %v", drift, err)
	}
	return index
}

func lockOf(t *testing.T, project string) manifest.Lock {
	t.Helper()
	lock, err := lockfile.Decode(mustRead(t, strings.TrimSuffix(project, ".toml")+".lock"))
	check(t, err)
	return lock
}

func TestDevInstall(t *testing.T) {
	svc, project, repo, out := devFixture(t)
	svc.Source, svc.Trust = nil, nil // no release is needed
	root := filepath.Dir(project)
	check(t, svc.AddDev(t.Context(), project, repo, "", Overrides{Config: map[string]any{"message": "hello"}}))
	mark := fixtureID + "@0.1.0-dev DEV (unverified, from " + repo + ")"
	if !strings.Contains(out.String(), mark) || !strings.Contains(out.String(), "Restart required") {
		t.Fatalf("add printed %s", out)
	}
	if got := string(mustRead(t, filepath.Join(root, devMain))); got != "-- one" {
		t.Fatalf("installed %q", got)
	}
	var settings struct{ Config map[string]any }
	check(t, json.Unmarshal(mustRead(t, filepath.Join(root, "mtmod/config/"+fixtureID+".json")), &settings))
	if settings.Config["message"] != "hello" {
		t.Fatalf("settings %+v", settings)
	}
	if index := string(mustRead(t, filepath.Join(root, "mtmod/runtime-index.json"))); !strings.Contains(index, fixtureID) {
		t.Fatalf("the host would not start it: %s", index)
	}
	if !exists(t, root, "mtmod/data/"+fixtureID) {
		t.Fatal("no data folder")
	}
	lock := lockOf(t, project)
	if len(lock.Packages) != 0 || len(lock.Dev) != 1 || lock.Dev[0] != fixtureID {
		t.Fatalf("lock %+v", lock)
	}
	if index := noDrift(t, project); index.Dev[fixtureID] != repo {
		t.Fatalf("index %+v", index.Dev)
	}
	for name, command := range map[string]func() error{
		"install": func() error { return svc.Install(t.Context(), project, false) },
		"plan":    func() error { return svc.Inspect(t.Context(), project, false, true, false) },
		"verify":  func() error { return svc.Inspect(t.Context(), project, false, false, false) },
		"doctor":  func() error { return svc.Doctor(project) },
	} {
		out.Reset()
		check(t, command())
		if !strings.Contains(out.String(), "DEV (unverified, from "+repo+")") || strings.Contains(out.String(), "Attested") {
			t.Fatalf("%s printed %s", name, out)
		}
		if name == "plan" && !strings.Contains(out.String(), "install "+mark) {
			t.Fatalf("plan printed %s", out)
		}
		if name == "install" && strings.Contains(out.String(), "Restart required") {
			t.Fatalf("an unchanged install printed %s", out)
		}
	}
	wantError(t, svc.UpdateTo(t.Context(), project, fixtureID, "1.0.0"), "DEV (unverified", "mtpm add")
	check(t, svc.Remove(t.Context(), project, fixtureID))
	if exists(t, root, "mtmod/mods") && exists(t, root, devMain) || !exists(t, root, "mtmod/data/"+fixtureID) {
		t.Fatal("remove left the mod or took its data")
	}
	if index := noDrift(t, project); len(index.Dev) != 0 || len(index.Claims) != 0 {
		t.Fatalf("index after remove %+v", index)
	}
}

func TestLockedRefusesDev(t *testing.T) {
	svc, project, repo, _ := devFixture(t)
	check(t, svc.AddDev(t.Context(), project, repo, "", Overrides{}))
	before := tree(t, filepath.Dir(project))
	refused := func(want string) {
		t.Helper()
		wantError(t, svc.Install(t.Context(), project, true), "--locked installs only attested releases", want)
		wantError(t, svc.Inspect(t.Context(), project, true, true, false), "--locked installs only attested releases", want)
		wantError(t, svc.Inspect(t.Context(), project, true, false, false), "--locked installs only attested releases", want)
	}
	refused(fixtureID + " is DEV (unverified, from " + repo + ")")
	if tree(t, filepath.Dir(project)) != before {
		t.Fatal("a refused install changed files")
	}
	// Without the entry in the settings the lock itself still says so.
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Dependencies = nil })
	refused("was written with DEV mods installed: " + fixtureID)
	check(t, svc.Install(t.Context(), project, false))
	check(t, svc.Install(t.Context(), project, true))
	if exists(t, filepath.Dir(project), devMain) {
		t.Fatal("the undeclared mod is still installed")
	}
}

func TestDevNeedsTheDeveloperSwitch(t *testing.T) {
	svc, project, repo, _ := devFixture(t)
	hot := func(on bool) { editRuntimeProfile(t, project, func(p *manifest.Project) { p.Runtime.HotReload = on }) }
	hot(false)
	before := tree(t, filepath.Dir(project))
	wantError(t, svc.AddDev(t.Context(), project, repo, "", Overrides{}), "developer switch", "hot_reload = true")
	if tree(t, filepath.Dir(project)) != before {
		t.Fatal("a refused add changed files")
	}
	hot(true)
	check(t, svc.AddDev(t.Context(), project, repo, "", Overrides{}))
	hot(false)
	wantError(t, svc.Install(t.Context(), project, false), "DEV (unverified", "developer switch")
	wantError(t, svc.Inspect(t.Context(), project, false, false, false), "developer switch")
	_, err := svc.SyncDev(t.Context(), filepath.Dir(project), fixtureID)
	wantError(t, err, "developer switch")
	hot(true)
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Security.RequireIndependent = true })
	wantError(t, svc.Install(t.Context(), project, false), "require_independent")
	hot(false)
	check(t, svc.Remove(t.Context(), project, fixtureID))
}

func TestDevToReleaseAndBack(t *testing.T) {
	svc, project, repo, out := devFixture(t)
	root := filepath.Dir(project)
	check(t, svc.AddDev(t.Context(), project, repo, "", Overrides{Features: map[string]bool{"startup": true}}))
	writeFile(t, filepath.Join(root, "mtmod/data", fixtureID, "save.txt"), "mine")
	for range 2 {
		out.Reset()
		check(t, addRuntimeFixture(t, svc, project))
		if !strings.Contains(out.String(), "Attested by GitHub") || strings.Contains(out.String(), "@0.1.0-dev") {
			t.Fatalf("the release printed %s", out)
		}
		lock := lockOf(t, project)
		if len(lock.Dev) != 0 || len(lock.Packages) != 1 || lock.Packages[0].Version != "1.0.0" || !lock.Packages[0].FeatureValues["startup"] {
			t.Fatalf("lock %+v", lock)
		}
		if index := noDrift(t, project); len(index.Dev) != 0 || exists(t, root, devMain) || !exists(t, root, "mods/demo/mod.dll") {
			t.Fatal("the working copy is still there")
		}
		check(t, svc.Install(t.Context(), project, true))
		// The release is still verified: a DEV entry changes nothing about that.
		check(t, svc.AddDev(t.Context(), project, repo, "", Overrides{}))
		if index := noDrift(t, project); index.Dev[fixtureID] == "" || !exists(t, root, devMain) || exists(t, root, "mods/demo/mod.dll") {
			t.Fatal("the release is still there")
		}
		if got := string(mustRead(t, filepath.Join(root, "mtmod/data", fixtureID, "save.txt"))); got != "mine" {
			t.Fatalf("data %q", got)
		}
	}
}

func TestReleaseNextToDevStaysVerified(t *testing.T) {
	svc, registry, project := newFixture(t)
	rewritePackages(t, registry, func(pkg *manifest.PackageManifest) { pkg.Engine.ModLoader = "1.x" })
	other, _ := runtimeFixture(t, true)
	svc.RuntimeFiles = other.RuntimeFiles
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Runtime.HotReload = true })
	repo := workingCopy(t)
	writeFile(t, filepath.Join(repo, "creator-release.toml"), modTable("[mod]", "you.demo", `"dedicated"`))
	check(t, svc.AddDev(t.Context(), project, repo, "", Overrides{}))
	registry.mu.Lock()
	signature := registry.assets[2]
	registry.assets[2] = append(append([]byte{}, signature...), ' ')
	registry.assets[2][100] ^= 1
	registry.mu.Unlock()
	if err := addRuntimeFixture(t, svc, project); err == nil {
		t.Fatal("a broken attestation was accepted next to a DEV mod")
	}
	registry.mu.Lock()
	registry.assets[2] = signature
	registry.mu.Unlock()
	check(t, addRuntimeFixture(t, svc, project))
	if lock := lockOf(t, project); len(lock.Packages) != 1 || lock.Packages[0].ID != fixtureID || len(lock.Dev) != 1 {
		t.Fatalf("lock %+v", lock)
	}
	noDrift(t, project)
}

func TestSyncDev(t *testing.T) {
	svc, project, repo, _ := devFixture(t)
	root := filepath.Dir(project)
	check(t, svc.AddDev(t.Context(), project, repo, "", Overrides{}))
	sync := func() DevSync {
		t.Helper()
		// The reload has neither a release source nor the UE4SS archive.
		done, err := (Service{}).SyncDev(t.Context(), root, fixtureID)
		check(t, err)
		return done
	}
	if done := sync(); done.Path != repo || len(done.Changed) != 0 {
		t.Fatalf("unchanged copy: %+v", done)
	}
	writeFile(t, filepath.Join(repo, "mod/Scripts/main.lua"), "-- two")
	writeFile(t, filepath.Join(repo, "mod/Scripts/part.lua"), "return 1")
	lock := mustRead(t, strings.TrimSuffix(project, ".toml")+".lock")
	if done := sync(); len(done.Changed) != 2 || !strings.Contains(done.String(), "2 files updated") {
		t.Fatalf("%+v", done)
	}
	if got := string(mustRead(t, filepath.Join(root, devMain))); got != "-- two" {
		t.Fatalf("installed %q", got)
	}
	// Renamed files do not stay behind, and settings come from the profile.
	check(t, os.Remove(filepath.Join(repo, "mod/Scripts/part.lua")))
	editRuntimeProfile(t, project, func(p *manifest.Project) {
		dep := p.Dependencies[fixtureID]
		dep.Config = map[string]any{"message": "changed"}
		p.Dependencies[fixtureID] = dep
	})
	sync()
	if exists(t, root, "mtmod/mods/"+fixtureID+"/Scripts/part.lua") || !strings.Contains(string(mustRead(t, filepath.Join(root, "mtmod/config/"+fixtureID+".json"))), "changed") {
		t.Fatal("the deleted file or the old setting is still there")
	}
	noDrift(t, project)
	if !bytes.Equal(lock, mustRead(t, strings.TrimSuffix(project, ".toml")+".lock")) {
		t.Fatal("a sync wrote the lock")
	}
	// A broken working copy changes nothing.
	check(t, os.Remove(filepath.Join(repo, "mod/Scripts/main.lua")))
	writeFile(t, filepath.Join(repo, "mod/Scripts/other.lua"), "")
	_, err := svc.SyncDev(t.Context(), root, fixtureID)
	wantError(t, err, "entrypoints.lua")
	noDrift(t, project)
	// The released fixture has no settings.
	editRuntimeProfile(t, project, func(p *manifest.Project) {
		dep := p.Dependencies[fixtureID]
		dep.Config = nil
		p.Dependencies[fixtureID] = dep
	})
	check(t, addRuntimeFixture(t, svc, project))
	if done, err := svc.SyncDev(t.Context(), root, fixtureID); err != nil || done.Path != "" {
		t.Fatalf("a released mod was synced: %+v, %v", done, err)
	}
}

func TestDevTakesTheModsOfTheTarget(t *testing.T) {
	for _, target := range []string{manifest.Client, manifest.Dedicated} {
		t.Run(target, func(t *testing.T) {
			svc, project, root := targetFixture(t, target, nil, nil)
			editRuntimeProfile(t, project, func(p *manifest.Project) { p.Runtime.HotReload = true })
			loader := clientProxyPath
			if target == manifest.Client {
				exetest.WriteClient(t, root, nil, "dwmapi.dll")
			} else {
				exetest.WriteServer(t, root, nil, "VERSION.dll")
				loader = serverProxyPath
			}
			repo := t.TempDir()
			recipe := "version = \"1.0.0\"\nrepository = \"you/mods\"\n"
			for id, targets := range map[string]string{"you.client": `"client"`, "you.dedicated": `"dedicated"`, "you.both": `["client", "dedicated"]`} {
				recipe += modTable("[[mods]]", id, targets)
				writeFile(t, filepath.Join(repo, "out", id, "Scripts/main.lua"), "--")
			}
			writeFile(t, filepath.Join(repo, "creator-release.toml"), recipe)
			wantError(t, svc.AddDev(t.Context(), project, repo, "", Overrides{}), "--build")
			check(t, svc.AddDev(t.Context(), project, repo, "out", Overrides{}))
			other := map[string]string{manifest.Client: manifest.Dedicated, manifest.Dedicated: manifest.Client}[target]
			if !exists(t, root, "mtmod/mods/you."+target) || !exists(t, root, "mtmod/mods/you.both") || exists(t, root, "mtmod/mods/you."+other) || !exists(t, root, loader) {
				t.Fatal("wrong mods or loader")
			}
			if index := string(mustRead(t, filepath.Join(root, "mtmod/runtime-index.json"))); !strings.Contains(index, `"target":"`+target+`"`) {
				t.Fatalf("runtime index %s", index)
			}
			check(t, svc.Remove(t.Context(), project, "you.both"))
			if index := noDrift(t, project); len(index.Dev) != 1 {
				t.Fatalf("index %+v", index.Dev)
			}
		})
	}
}

// The launcher API runs the service with Root set.
func TestLauncherRefusesDev(t *testing.T) {
	svc, project, repo, _ := devFixture(t)
	check(t, svc.AddDev(t.Context(), project, repo, "", Overrides{}))
	launcher := Service{Root: filepath.Dir(project), RuntimeFiles: svc.RuntimeFiles}
	_, err := launcher.InspectDirect(project)
	wantError(t, err, "only attested releases")
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Dependencies = nil })
	_, err = launcher.InspectDirect(project)
	wantError(t, err, "only attested releases")
	// A launcher keeps its settings elsewhere. mtpm manages this folder, until its
	// settings are gone and the launcher would take over.
	own := filepath.Join(t.TempDir(), "motortown.toml")
	if installed, err := launcher.InspectDirect(own); err != nil || installed.Owner != project {
		t.Fatalf("owner %q, %v", installed.Owner, err)
	}
	check(t, os.Remove(project))
	_, err = launcher.InspectDirect(own)
	wantError(t, err, "only attested releases", fixtureID)
}

// The mod in a working copy may ship an empty folder, which Git drops.
func TestDevWithEmptyFolder(t *testing.T) {
	svc, project, repo, _ := devFixture(t)
	check(t, os.Mkdir(filepath.Join(repo, "mod/native"), fs.FileMode(0755)))
	check(t, svc.AddDev(t.Context(), project, repo, "", Overrides{}))
	check(t, svc.Install(t.Context(), project, false))
	check(t, svc.Doctor(project))
}
