package commands

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe/exetest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// targetFixture is a profile for target and a runtime mod that declares
// targets. The game folder is still empty.
func targetFixture(t *testing.T, target string, targets, exes []string) (Service, string, string) {
	t.Helper()
	svc, registry, project := newFixture(t)
	rewritePackages(t, registry, func(pkg *manifest.PackageManifest) {
		pkg.Engine.ModLoader = "1.x"
		pkg.Targets, pkg.TestedClientEXEs = targets, exes
	})
	svc.RuntimeFiles = func(_ context.Context, target, _, _ string) (map[string][]byte, error) {
		proxy := map[string]string{manifest.Dedicated: serverProxyPath, manifest.Client: clientProxyPath}[target]
		return map[string][]byte{proxy: []byte("proxy"), runtimePrefix + "UE4SS.dll": []byte("runtime")}, nil
	}
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Target.Type = target })
	return svc, project, filepath.Dir(project)
}

func tree(t *testing.T, root string) string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, name+" "+hash(mustRead(t, name)))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(names, "\n")
}

func clientHash(t *testing.T, root string) string {
	t.Helper()
	return hash(mustRead(t, filepath.Join(root, "MotorTown/Binaries/Win64/MotorTown-Win64-Shipping.exe")))
}

func TestPackageForTheOtherTargetIsRefused(t *testing.T) {
	for name, test := range map[string]struct {
		profile string
		targets []string
		want    string
	}{
		"undeclared on client":     {"client", nil, `this mod is for target "dedicated", but the profile's [target] type is "client"`},
		"client on dedicated":      {"dedicated", []string{"client"}, `this mod is for target "client", but the profile's [target] type is "dedicated"`},
		"client without a setting": {"", []string{"client"}, `this mod is for target "client", but the profile's [target] type is "dedicated"`},
	} {
		t.Run(name, func(t *testing.T) {
			svc, project, root := targetFixture(t, test.profile, test.targets, nil)
			if test.profile == "client" {
				exetest.WriteClient(t, root, nil, "dwmapi.dll")
			} else {
				exetest.WriteServer(t, root, nil, "VERSION.dll")
			}
			before := mustRead(t, project)
			wantError(t, addRuntimeFixture(t, svc, project), fixtureID+"@1.0.0", test.want, "nothing was installed")
			if !bytes.Equal(before, mustRead(t, project)) || exists(t, root, runtimePrefix) || exists(t, root, "mtmod") || exists(t, root, "mods") ||
				exists(t, root, clientProxyPath) || exists(t, root, serverProxyPath) || exists(t, root, strings.TrimSuffix(filepath.Base(project), ".toml")+".lock") {
				t.Fatal("refused install changed the game folder")
			}
		})
	}
}

func TestFolderOfTheOtherTargetIsRefused(t *testing.T) {
	both := []string{"client", "dedicated"}
	for name, test := range map[string]struct {
		target string
		write  func(root string)
		want   string
	}{
		"server folder for a client": {"client", func(root string) { exetest.WriteServer(t, root, nil, "VERSION.dll") }, `holds the program of "dedicated"`},
		"client folder for a server": {"dedicated", func(root string) { exetest.WriteClient(t, root, nil, "dwmapi.dll") }, `holds the program of "client"`},
		"no game for a client":       {"client", func(string) {}, "set target.root to the game's folder"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, project, root := targetFixture(t, test.target, both, nil)
			test.write(root)
			before := tree(t, root)
			wantError(t, addRuntimeFixture(t, svc, project), `type is "`+test.target+`"`, test.want, "nothing was installed")
			wantError(t, svc.Inspect(t.Context(), project, false, true, false), test.want)
			if tree(t, root) != before {
				t.Fatal("refused install changed the game folder")
			}
		})
	}
}

func TestClientInstallAndLock(t *testing.T) {
	game := t.TempDir()
	exetest.WriteClient(t, game, nil, "dwmapi.dll")
	tested := clientHash(t, game)
	svc, project, root := targetFixture(t, "client", []string{"client", "dedicated"}, []string{tested})
	exetest.WriteClient(t, root, nil, "dwmapi.dll")
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	if !exists(t, root, clientProxyPath) || exists(t, root, serverProxyPath) {
		t.Fatal("wrong loader for the client")
	}
	if index := string(mustRead(t, filepath.Join(root, "mtmod/runtime-index.json"))); !strings.Contains(index, `"target":"client"`) {
		t.Fatalf("runtime index: %s", index)
	}
	settings := string(mustRead(t, filepath.Join(root, filepath.FromSlash(runtimePrefix+"UE4SS-settings.ini"))))
	for _, key := range []string{"EnableHotReloadSystem", "EnableAutoReloadingLuaMods", "EnableDebugKeyBindings", "ConsoleEnabled", "GuiConsoleEnabled", "GuiConsoleVisible"} {
		if !strings.Contains(strings.ReplaceAll(settings, " ", ""), key+"=0") {
			t.Fatalf("%s is not off: %s", key, settings)
		}
	}
	lockPath := strings.TrimSuffix(project, ".toml") + ".lock"
	raw := mustRead(t, lockPath)
	lock, err := lockfile.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if lock.Target.Type != "client" || lock.Packages[0].CompatibilityStatus != "tested" || !strings.Contains(lock.Packages[0].CompatibilityReason, tested) {
		t.Fatalf("lock: %+v", lock)
	}
	if again, err := lockfile.Encode(lock); err != nil || !bytes.Equal(again, raw) {
		t.Fatalf("lock round trip: %v\n%s", err, again)
	}
	if err := svc.Install(t.Context(), project, true); err != nil {
		t.Fatal(err)
	}

	// The lock belongs to the client.
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Target.Type = "dedicated" })
	exetest.WriteServer(t, root, nil, "VERSION.dll")
	wantError(t, svc.Install(t.Context(), project, true), "target.type (dedicated, locked client) differs")
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Target.Type = "client" })

	// A game update that no longer loads UE4SS.
	exetest.WriteClient(t, root, nil, "KERNEL32.dll")
	wantError(t, svc.Install(t.Context(), project, true), "the game EXE does not import dwmapi.dll, so UE4SS would never load")
}

func TestUntestedClientEXE(t *testing.T) {
	for name, listed := range map[string][]string{"not listed": {strings.Repeat("a", 64)}, "no list": nil} {
		t.Run(name, func(t *testing.T) {
			svc, project, root := targetFixture(t, "client", []string{"client"}, listed)
			exetest.WriteClient(t, root, nil, "dwmapi.dll")
			want := "the mod was not tested with this client EXE, sha256 " + clientHash(t, root)
			svc.Strict = true
			wantError(t, addRuntimeFixture(t, svc, project), "compatibility unknown", want)
			if exists(t, root, clientProxyPath) {
				t.Fatal("strict install changed the game folder")
			}
			svc.Strict = false
			var out bytes.Buffer
			svc.Output = &out
			if err := addRuntimeFixture(t, svc, project); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "compatibility unknown: "+want) {
				t.Fatalf("output: %s", out.String())
			}
		})
	}
}

func TestAcceptedUntestedClientEXE(t *testing.T) {
	svc, project, root := targetFixture(t, "client", []string{"client"}, []string{strings.Repeat("a", 64)})
	exetest.WriteClient(t, root, nil, "dwmapi.dll")
	svc.Strict = true
	wantError(t, addRuntimeFixture(t, svc, project), "not tested with this client EXE", "Nothing was installed", "--allow unknown-build")
	if exists(t, root, clientProxyPath) {
		t.Fatal("a refused install changed the game folder")
	}
	var out bytes.Buffer
	svc.Output, svc.Allow = &out, []string{UnknownBuild, NoScan}
	check(t, addRuntimeFixture(t, svc, project))
	pin := lockOf(t, project).Packages[0]
	policy := readPolicy(t, project)
	if want := pin.SHA256 + ":" + clientHash(t, root); len(policy.AllowUnknownBuild) != 1 || policy.AllowUnknownBuild[0] != want {
		t.Fatalf("recorded %v, want %s", policy.AllowUnknownBuild, want)
	}
	if !strings.Contains(out.String(), "Accepted in "+filepath.Base(project)) {
		t.Fatalf("output %s", out.String())
	}
	svc.Allow = nil
	check(t, svc.Install(t.Context(), project, false))
	check(t, svc.Install(t.Context(), project, true))
	check(t, svc.Inspect(t.Context(), project, true, false, false))
	// The decision is for this version and this EXE.
	svc.Allow = []string{NoScan}
	wantError(t, svc.UpdateTo(t.Context(), project, fixtureID, "1.1.0"), fixtureID+"@1.1.0", "--allow unknown-build")
	exetest.WriteClient(t, root, []byte("game update"), "dwmapi.dll")
	wantError(t, svc.Install(t.Context(), project, true), "not tested with this client EXE", "run mtpm install --allow unknown-build")
	wantError(t, svc.Install(t.Context(), project, false), "--allow unknown-build")
}

// The waiver is only about the client EXE.
func TestUnknownBuildWaivesNothingElse(t *testing.T) {
	svc, project, root := targetFixture(t, "", nil, nil)
	exetest.WriteServer(t, root, nil, "VERSION.dll")
	svc.Strict, svc.Allow = true, []string{UnknownBuild, NoScan}
	wantError(t, addRuntimeFixture(t, svc, project), "target game build is unavailable", "Set target.game_build")
	svc, registry, project := newFixture(t)
	registry.mu.Lock()
	registry.assets[2] = append([]byte("x"), registry.assets[2]...)
	registry.mu.Unlock()
	svc.Allow = []string{UnknownBuild, NoScan}
	if err := addRuntimeFixture(t, svc, project); err == nil || strings.Contains(err.Error(), "--allow") {
		t.Fatalf("broken attestation: %v", err)
	}
}

func TestClientThatCannotLoadUE4SSChangesNothing(t *testing.T) {
	svc, project, root := targetFixture(t, "client", []string{"client"}, nil)
	exetest.WriteClient(t, root, nil, "VERSION.dll")
	wantError(t, addRuntimeFixture(t, svc, project), "MotorTown-Win64-Shipping.exe: the game EXE does not import dwmapi.dll, so UE4SS would never load", "nothing was installed")
	if exists(t, root, clientProxyPath) || exists(t, root, runtimePrefix) || exists(t, root, "mtmod") {
		t.Fatal("refused install changed the game folder")
	}
}

func TestProfileWithoutTargetMeansDedicated(t *testing.T) {
	svc, project, root := targetFixture(t, "", nil, nil)
	exetest.WriteServer(t, root, nil, "VERSION.dll")
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	lockPath := strings.TrimSuffix(project, ".toml") + ".lock"
	raw := string(mustRead(t, lockPath))
	if !strings.Contains(raw, "type = 'dedicated'\n") || !exists(t, root, serverProxyPath) {
		t.Fatalf("lock: %s", raw)
	}
	// A lock from before there were targets stays valid.
	if err := os.WriteFile(lockPath, []byte(strings.Replace(raw, "type = 'dedicated'\n", "", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := svc.Install(t.Context(), project, true); err != nil {
		t.Fatal(err)
	}
}

func TestClientProfileKeepsItsText(t *testing.T) {
	svc, project, root := targetFixture(t, "client", []string{"client"}, nil)
	exetest.WriteClient(t, root, nil, "dwmapi.dll")
	text := strings.Replace(operatorProfile, "[target]\n", "[target]\ntype = \"client\" # my own PC\n", 1)
	if err := os.WriteFile(project, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	if got := string(mustRead(t, project)); !strings.HasPrefix(got, text) || !strings.Contains(got, fixtureID) {
		t.Fatalf("profile:\n%s", got)
	}
	if err := svc.Remove(t.Context(), project, fixtureID); err != nil {
		t.Fatal(err)
	}
	if got := string(mustRead(t, project)); got != text {
		t.Fatalf("profile after remove:\n%s", got)
	}
}
