package commands

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

func demoFile(project string) string {
	return filepath.Join(filepath.Dir(project), "mods", "demo", "mod.dll")
}

func lockPathOf(project string) string {
	return filepath.Join(filepath.Dir(project), "server.lock")
}

func writeFile(t *testing.T, name, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

// Someone with write access to the game tree rewrites the files and .mtpm alike.
func TestForgedOwnershipDoesNotAuthorise(t *testing.T) {
	for name, forge := range map[string]func(*testing.T, string){
		"replaced file and hash": func(t *testing.T, project string) {
			writeFile(t, demoFile(project), "forged")
			editIndex(t, project, func(index *ownership.Index) {
				for i := range index.Claims {
					if index.Claims[i].Kind == ownership.File {
						index.Claims[i].SHA256 = ownership.Hash([]byte("forged"))
					}
				}
			})
		},
		"no claims": func(t *testing.T, project string) {
			if err := os.RemoveAll(filepath.Join(filepath.Dir(project), "mods")); err != nil {
				t.Fatal(err)
			}
			editIndex(t, project, func(index *ownership.Index) { index.Claims = nil })
		},
		"directory claim dropped beside an extra file": func(t *testing.T, project string) {
			writeFile(t, filepath.Join(filepath.Dir(demoFile(project)), "evil.lua"), "x")
			editIndex(t, project, func(index *ownership.Index) {
				kept := index.Claims[:0]
				for _, claim := range index.Claims {
					if claim.Kind != ownership.Directory {
						kept = append(kept, claim)
					}
				}
				index.Claims = kept
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, net, project := installedFixture(t)
			forge(t, project)
			// Falling back to the releases is all that matters here: what the
			// full install then does with a forged index is its existing job.
			used, err := lockedInstall(t, svc, net, project)
			if !used {
				t.Fatalf("forged state accepted offline: %v", err)
			}
		})
	}
}

func TestLockWithoutDigestsIsNeverOffline(t *testing.T) {
	svc, net, project := installedFixture(t)
	lock, err := lockfile.Decode(mustRead(t, lockPathOf(project)))
	if err != nil {
		t.Fatal(err)
	}
	if lock.Packages[0].FilesSHA256 == "" {
		t.Fatal("add recorded no file digest")
	}
	lock.Packages[0].FilesSHA256 = ""
	old, err := lockfile.Encode(lock)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, lockPathOf(project), string(old))
	for range 2 {
		out := &bytes.Buffer{}
		svc.Output = out
		used, err := lockedInstall(t, svc, net, project)
		if !used || err != nil || strings.Count(out.String(), "refresh") != 1 {
			t.Fatalf("network=%v err=%v: %s", used, err, out)
		}
		if !bytes.Equal(old, mustRead(t, lockPathOf(project))) {
			t.Fatal("locked install wrote the lock")
		}
	}
	if err := svc.Install(t.Context(), project, false); err != nil {
		t.Fatal(err)
	}
	expectOffline(t, svc, net, project)
}

func TestUnchangedLockedInstallRefusesExtraEntries(t *testing.T) {
	for _, extra := range []string{"evil.lua", "Scripts/evil.lua"} {
		svc, net, project := installedFixture(t)
		writeFile(t, filepath.Join(filepath.Dir(demoFile(project)), extra), "x")
		net.offline = true
		if _, err := lockedInstall(t, svc, net, project); err == nil || !strings.Contains(err.Error(), "refusing to overwrite modified or unowned file") {
			t.Fatalf("%s: %v", extra, err)
		}
		if err := svc.Doctor(project); err == nil || !strings.Contains(err.Error(), "unowned mods/demo/") {
			t.Fatalf("doctor %s: %v", extra, err)
		}
	}
}

func TestTrustRevisionNeverGoesBack(t *testing.T) {
	svc, net, project := installedFixture(t)
	svc.Keyring.Revision, svc.TrustRevision = 2, 2
	if _, err := lockedInstall(t, svc, net, project); err != nil {
		t.Fatal(err)
	}
	svc.Keyring.Revision, svc.TrustRevision = 1, 1
	refused := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "already used on this target") {
			t.Fatalf("older keyring accepted: %v", err)
		}
	}
	refused(svc.Install(t.Context(), project, false))
	refused(svc.Install(t.Context(), project, true))
	if err := svc.Uninstall(t.Context(), project); err != nil {
		t.Fatal(err)
	}
	refused(svc.Install(t.Context(), project, true))
}

func TestOwnershipIndexStaysReadableByOlderVersions(t *testing.T) {
	_, _, project := installedFixture(t)
	raw := mustRead(t, filepath.Join(filepath.Dir(project), ".mtpm", "ownership.json"))
	for _, field := range []string{`"verified"`, `"trust_revision"`, `"Spelling"`} {
		if bytes.Contains(raw, []byte(field)) {
			t.Fatalf("new field in ownership.json: %s", field)
		}
	}
}

func TestReplacesChecksConfiguredModFolders(t *testing.T) {
	settings := runtimePrefix + "UE4SS-settings.ini"
	shared := "MotorTown/Binaries/Win64/SharedMods/"
	for _, test := range []struct {
		name, ini, file, data, want string
	}{
		{"added folder", "+ModsFolderPaths = ../SharedMods", shared + "OldMod/enabled.txt", "", "SharedMods/OldMod/enabled.txt"},
		{"replaced folder", `ModsFolderPath = ..\SharedMods`, shared + "OldMod/enabled.txt", "", "SharedMods/OldMod/enabled.txt"},
		{"mods.txt of added folder", "+ModsFolderPaths = ../SharedMods", shared + "mods.txt", "OldMod : 1\n", "SharedMods/mods.txt line 1"},
		{"controlling mods.txt", "ControllingModsTxt = ../SharedMods/list.txt", shared + "list.txt", "OldMod : 1\n", "SharedMods/list.txt line 1"},
		{"absolute", "+ModsFolderPaths = C:/MyMods", "", "", "cannot be checked"},
		{"outside the root", "+ModsFolderPaths = ../../../../../elsewhere", "", "", "cannot be checked"},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, project, _ := legacyFixture(t, "OldMod")
			root := filepath.Dir(project)
			writeFile(t, filepath.Join(root, filepath.FromSlash(settings)), "[Overrides]\n; +ModsFolderPaths = C:/comment\n"+test.ini+"\n")
			writeFile(t, filepath.Join(root, filepath.FromSlash(runtimePrefix+"Mods/OldMod/Scripts/main.lua")), "return 1")
			writeFile(t, filepath.Join(root, filepath.FromSlash(shared+"OldMod/Scripts/main.lua")), "return 1")
			if test.file != "" {
				writeFile(t, filepath.Join(root, filepath.FromSlash(test.file)), test.data)
			}
			if err := addLegacyFixture(t, svc, project); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("want %q, got %v", test.want, err)
			}
		})
	}
}

func TestDebugModsInConfiguredFolder(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, filepath.FromSlash(runtimePrefix+"UE4SS-settings.ini")), "[Overrides]\n+ModsFolderPaths = ../SharedMods\n")
	writeFile(t, filepath.Join(root, filepath.FromSlash("MotorTown/Binaries/Win64/SharedMods/Keybinds/enabled.txt")), "")
	if err := rejectDebugMods(root); err == nil || !strings.Contains(err.Error(), "Keybinds") {
		t.Fatal(err)
	}
}

func TestUnchangedLockedInstallChecksSettingSpelling(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	net := observe(t, &svc)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	expectOffline(t, svc, net, project)
	name := filepath.Join(filepath.Dir(project), filepath.FromSlash(runtimePrefix+"UE4SS-settings.ini"))
	raw := string(mustRead(t, name))
	writeFile(t, name, strings.Replace(raw, "GuiConsoleEnabled", "guiconsoleenabled", 1))
	if used, err := lockedInstall(t, svc, net, project); !used || err != nil {
		t.Fatalf("network=%v: %v", used, err)
	}
	if string(mustRead(t, name)) != raw {
		t.Fatal("spelling not corrected")
	}
}

func TestUnchangedLockedInstallRepairsSecretMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes")
	}
	svc, _, project := newFixture(t)
	net := observe(t, &svc)
	t.Setenv("FIXTURE_SECRET", "value")
	editRuntimeProfile(t, project, func(p *manifest.Project) {
		p.Secrets = map[string]string{"server.json#/key": "env:FIXTURE_SECRET"}
	})
	if err := addLegacyFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(filepath.Dir(project), "server.json")
	if err := os.Chmod(name, 0644); err != nil {
		t.Fatal(err)
	}
	expectOffline(t, svc, net, project)
	if info, err := os.Stat(name); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("mode %v: %v", info.Mode(), err)
	}
}

func TestKeepReplaced(t *testing.T) {
	svc, project, out := legacyFixture(t, "OldMod", "OldReload")
	net := observe(t, &svc)
	if err := addLegacyFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	writeLegacy(t, project, "OldMod/enabled.txt", "")
	keep := func(names ...string) {
		editRuntimeProfile(t, project, func(p *manifest.Project) {
			dep := p.Dependencies[fixtureID]
			dep.KeepReplaced = names
			p.Dependencies[fixtureID] = dep
		})
	}
	if err := svc.Install(t.Context(), project, false); err == nil || !strings.Contains(err.Error(), "keep_replaced") {
		t.Fatal(err)
	}
	keep("oldmod")
	if err := svc.Install(t.Context(), project, true); err == nil || !strings.Contains(err.Error(), "keep_replaced differ") {
		t.Fatalf("locked: %v", err)
	}
	out.Reset()
	if err := svc.Inspect(t.Context(), project, false, true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "keep_replaced: OldMod") {
		t.Fatalf("plan: %s", out)
	}
	if err := svc.Install(t.Context(), project, false); err != nil {
		t.Fatal(err)
	}
	expectOffline(t, svc, net, project)
	if err := svc.Doctor(project); err != nil {
		t.Fatal(err)
	}
	// The other name stays refused.
	writeLegacy(t, project, "OldReload/enabled.txt", "")
	if err := svc.Install(t.Context(), project, true); err == nil || !strings.Contains(err.Error(), "replaces OldReload") {
		t.Fatal(err)
	}
	keep("../x")
	if err := svc.Install(t.Context(), project, false); err == nil || !strings.Contains(err.Error(), "keep_replaced") {
		t.Fatalf("invalid name: %v", err)
	}
}

func TestUnchangedLockedInstallAfterInterruptedCommit(t *testing.T) {
	svc, net, project := installedFixture(t)
	target := demoFile(project)
	state := filepath.Join(filepath.Dir(target), ".mtpm-"+strings.Repeat("0", 32)+"-0")
	writeFile(t, filepath.Join(state, "old"), string(mustRead(t, target)))
	writeFile(t, target, "half written")
	// The journal of a process killed while activating its only change.
	journal := `{"Count":1,"ID":"` + strings.Repeat("0", 32) + `","Phase":"activating","Entries":[{` +
		`"Path":` + quoted(target) + `,"StateDir":` + quoted(state) +
		`,"Stage":` + quoted(filepath.Join(state, "new")) + `,"Backup":` + quoted(filepath.Join(state, "old")) +
		`,"Recovery":` + quoted(filepath.Join(state, "recovery")) + `,"Existing":true}]}`
	writeFile(t, filepath.Join(filepath.Dir(project), ".mtpm", "journal.json"), journal)
	expectOffline(t, svc, net, project)
	if got := string(mustRead(t, target)); got != "1.0.0" {
		t.Fatalf("not rolled back: %q", got)
	}
}

func quoted(path string) string {
	data, _ := json.Marshal(path)
	return string(data)
}
