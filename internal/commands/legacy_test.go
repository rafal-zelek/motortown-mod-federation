package commands

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/termtext"
)

func legacyFixture(t *testing.T, names ...string) (Service, string, *bytes.Buffer) {
	t.Helper()
	svc, registry, project := newFixture(t)
	rewritePackages(t, registry, func(pkg *manifest.PackageManifest) { pkg.Replaces = names })
	out := &bytes.Buffer{}
	svc.Output = out
	return svc, project, out
}

func addLegacyFixture(t *testing.T, svc Service, project string) error {
	t.Helper()
	return svc.Add(t.Context(), project, resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}, Overrides{})
}

func writeLegacy(t *testing.T, project, name, content string) {
	t.Helper()
	filename := filepath.Join(filepath.Dir(project), filepath.FromSlash(runtimePrefix+"Mods/"+name))
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

// snapshot records the path, type and file bytes of everything below Mods.
// Modification times are left out on purpose: NTFS refreshes a directory's
// time, as listed in its parent, only once the directory is opened, so merely
// reading the tree (this walk included) makes it appear to change on Windows.
func snapshot(t *testing.T, project string) map[string]string {
	t.Helper()
	result := map[string]string{}
	root := filepath.Join(filepath.Dir(project), filepath.FromSlash(runtimePrefix+"Mods"))
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		value := entry.Type().String()
		if entry.Type().IsRegular() {
			data := mustRead(t, name)
			value += fmt.Sprintf(" %d %s", len(data), data)
		}
		result[name] = value
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func assertUnchanged(t *testing.T, project string, before map[string]string) {
	t.Helper()
	after := snapshot(t, project)
	for name, value := range before {
		if got, exists := after[name]; !exists || got != value {
			t.Fatalf("modified or removed %s", name)
		}
	}
	for name := range after {
		if _, exists := before[name]; !exists {
			t.Fatalf("created %s", name)
		}
	}
}

func TestLegacyModRefusesInstall(t *testing.T) {
	for _, tc := range []struct {
		name, dir, modsTxt, marker string
		want                       string // empty: the install succeeds
		notice                     bool
	}{
		{name: "absent", modsTxt: "OldMod : 1\n"},
		{name: "mods.txt", dir: "OldMod", modsTxt: "OldMod : 1\n", want: "mods.txt line 1 (OldMod : 1)"},
		{name: "BOM, comment, spaces and case", dir: "oldmod", modsTxt: "\ufeffOLDMOD:1\r\n; OldMod : 1\r\nOther : 1\r\n  Old Mod  :  1\r\n", want: "mods.txt line 1 (OldMod : 1) and " + runtimePrefix + "Mods/mods.txt line 4"},
		{name: "enabled.txt", dir: "OldMod", modsTxt: "OldMod : 0\n", marker: "enabled.txt", want: "Mods/OldMod/enabled.txt"},
		{name: "case variant marker", dir: "OLDMOD", marker: "Enabled.TXT", want: "Mods/OLDMOD/Enabled.TXT"},
		{name: "disabled", dir: "OldMod", modsTxt: "OldMod : 0\n; OldMod : 1\n", notice: true},
		{name: "unlisted", dir: "OldMod", notice: true},
		{name: "similar name", dir: "OldModTwo", modsTxt: "OldModTwo : 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, project, out := legacyFixture(t, "OldMod")
			writeLegacy(t, project, "keep.me", "x")
			if tc.modsTxt != "" {
				writeLegacy(t, project, "mods.txt", tc.modsTxt)
			}
			if tc.dir != "" {
				writeLegacy(t, project, tc.dir+"/Scripts/main.lua", "return 1")
			}
			if tc.marker != "" {
				writeLegacy(t, project, tc.dir+"/"+tc.marker, "")
			}
			before := snapshot(t, project)
			desired := mustRead(t, project)
			err := addLegacyFixture(t, svc, project)
			assertUnchanged(t, project, before)
			if !strings.Contains(out.String(), "replaces standalone UE4SS mods: OldMod") {
				t.Fatalf("declared names not shown: %s", out)
			}
			if got := strings.Contains(out.String(), "present but disabled"); got != tc.notice {
				t.Fatalf("notice=%v: %s", got, out)
			}
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), fixtureID+" replaces ") {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			if !bytes.Equal(desired, mustRead(t, project)) {
				t.Fatal("refused add edited the profile")
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(project), "mods", "demo")); !os.IsNotExist(err) {
				t.Fatalf("refused add installed files: %v", err)
			}
		})
	}
}

func TestLegacyModsAllListedAndDoctor(t *testing.T) {
	svc, project, out := legacyFixture(t, "OldMod", "OldReload")
	if err := addLegacyFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	if err := svc.Doctor(project); err != nil {
		t.Fatal(err)
	}
	// A deployment script restores the standalone copies after the install.
	writeLegacy(t, project, "OldMod/Scripts/main.lua", "return 1")
	writeLegacy(t, project, "OldReload/enabled.txt", "")
	writeLegacy(t, project, "mods.txt", "OldMod : 1\n")
	before := snapshot(t, project)
	for name, run := range map[string]func() error{
		"doctor":  func() error { return svc.Doctor(project) },
		"install": func() error { return svc.Install(t.Context(), project, false) },
		"locked":  func() error { return svc.Install(t.Context(), project, true) },
		"update":  func() error { return svc.UpdateTo(t.Context(), project, fixtureID, "1.0.0") },
	} {
		err := run()
		if err == nil || !strings.Contains(err.Error(), "replaces OldMod, enabled by") || !strings.Contains(err.Error(), "replaces OldReload, enabled by") {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%s: %v", name, err)
	}
	assertUnchanged(t, project, before)
	// Removing the package ends the conflict.
	if err := svc.Remove(t.Context(), project, fixtureID); err != nil {
		t.Fatal(err, out)
	}
	if err := svc.Doctor(project); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyModRefusesRuntimePackage(t *testing.T) {
	svc, registry, project := newFixture(t)
	rewritePackages(t, registry, func(pkg *manifest.PackageManifest) {
		pkg.Engine.ModLoader, pkg.Replaces = ">=1.0.0 <2.0.0", []string{"OldMod"}
	})
	svc.RuntimeFiles = func(context.Context, string, string, string) (map[string][]byte, error) {
		t.Fatal("UE4SS requested before the legacy mod check")
		return nil, nil
	}
	writeLegacy(t, project, "OldMod/enabled.txt", "")
	if err := addLegacyFixture(t, svc, project); err == nil || !strings.Contains(err.Error(), "replaces OldMod") {
		t.Fatal(err)
	}
}

func TestHandCraftedReplacesRejected(t *testing.T) {
	for _, name := range []string{"../../x", "..", "a/b", `a\b`, "Old\x1b[2J\nMod", "BPModLoaderMod", "mtmodhost"} {
		svc, project, out := legacyFixture(t, name)
		err := addLegacyFixture(t, svc, project)
		if err == nil || !strings.Contains(err.Error(), "replaces") {
			t.Fatalf("%q accepted: %v", name, err)
		}
		if strings.ContainsRune(termtext.Lines(err.Error())+out.String(), '\x1b') {
			t.Fatalf("unescaped control character: %q %q", err, out)
		}
	}
}
