package release

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

const compactRecipe = `[mod]
id = "test.demo"
name = "Demo Mod"
target = "dedicated"
version = "1.0.0"
repository = "example/mods"
license = "MIT"

[compatibility]
game_builds = ["0.7.21-B1194"]
mod_loader = ">=1.0.0-rc.1 <2.0.0"

[entrypoints]
lua = "Scripts/main.lua"
native = "native/production.dll"

[features]
resume = {type = "boolean", default = false}

[config.auto_repair]
threshold = {type = "number", default = 0.1, min = 0, max = 1}
`

func compactRecipeFixture(t *testing.T) (string, string, RecipeOptions) {
	t.Helper()
	filename, input, opts := creatorFixture(t)
	for _, name := range []string{"prod.zip", "dev.zip"} {
		if err := os.Remove(filepath.Join(input, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"Scripts", "native", "empty"} {
		if err := os.Mkdir(filepath.Join(input, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(input, "Scripts", "main.lua"), []byte("return {}"))
	mustWrite(t, filepath.Join(input, "native", "production.dll"), []byte("fixture"))
	mustWrite(t, filepath.Join(input, "mod.toml"), []byte("runtime config"))
	mustWrite(t, filename, []byte(compactRecipe))
	return filename, input, opts
}

func TestDeclarativeRecipeBundle(t *testing.T) {
	recipe, input, opts := compactRecipeFixture(t)
	mustWrite(t, recipe, []byte(strings.Replace(compactRecipe, "license = \"MIT\"", "license = \"MIT\"\nreplaces = [\"OldMod\", \"OldReload\"]", 1)))
	spec, done, err := LoadCreatorRecipe(recipe, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	out := filepath.Join(input, "release")
	if _, err := Bundle(context.Background(), spec.RecipeInputDir(), spec, BundleOptions{OutputDir: out}); err != nil {
		t.Fatal(err)
	}
	_, err = LoadRecipeHistory(recipe, "")
	if err != nil {
		t.Fatal(err)
	}
	verified, err := Verify(filepath.Join(out, RootName))
	if err != nil {
		t.Fatal(err)
	}
	pkg := verified.Packages[0]
	if !slices.Equal(pkg.Replaces, []string{"OldMod", "OldReload"}) {
		t.Fatalf("replaces: %q", pkg.Replaces)
	}
	if verified.Root.Artifacts[0].PackagePath != "dedicated" || pkg.ID != "test.demo" || pkg.License != "MIT" ||
		pkg.Engine.ModLoader != ">=1.0.0-rc.1 <2.0.0" || len(pkg.TestedBuilds) != 1 || pkg.TestedBuilds[0] != "0.7.21-B1194" {
		t.Fatalf("unexpected verified manifest: %+v", pkg)
	}
	if len(pkg.ManagedPaths) != 2 || pkg.ManagedPaths[0].Target != "mtmod/mods/test.demo" || pkg.ManagedPaths[0].Strategy != "directory" ||
		pkg.ManagedPaths[1].Target != "mtmod/config/test.demo.json" || pkg.ManagedPaths[1].Strategy != "json-keys" {
		t.Fatalf("unexpected file ownership: %+v", pkg.ManagedPaths)
	}
	bundle, err := zip.OpenReader(filepath.Join(out, "dedicated.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer bundle.Close()
	read := func(name string) []byte {
		t.Helper()
		value, err := archive.ReadEntry(&bundle.Reader, name)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if string(read("payload/mod.toml")) != "runtime config" || string(read("payload/Scripts/main.lua")) != "return {}" {
		t.Fatal("build payload changed")
	}
	if info, err := bundle.Open("payload/empty"); err != nil {
		t.Fatalf("empty build directory missing: %v", err)
	} else {
		info.Close()
	}
	var descriptor struct {
		Version     string
		Entrypoints struct{ Lua, Native string }
	}
	if err := json.Unmarshal(read("payload/mtmod-runtime.json"), &descriptor); err != nil ||
		descriptor.Version != "1.0.0" || descriptor.Entrypoints.Lua != "Scripts/main.lua" || descriptor.Entrypoints.Native != "native/production.dll" {
		t.Fatalf("unexpected runtime descriptor: %+v, %v", descriptor, err)
	}
	// Someone installing by hand copies this file to mtmod/config/<id>.json.
	if got, want := string(read("effective-config.json")), `{"config":{"auto_repair":{"threshold":0.1}},"features":{"resume":false}}`+"\n"; got != want {
		t.Fatalf("effective-config.json = %s, want %s", got, want)
	}
	values := config.DependencyConfig{Schema: read(pkg.Config.Schema), Defaults: read(pkg.Config.Defaults)}
	check := func(wantConfig, wantFeatures string) {
		t.Helper()
		rendered, err := config.Render(pkg, values, manifest.Target{})
		if err != nil {
			t.Fatal(err)
		}
		if len(rendered) != 1 || len(rendered[0].Edits) != 2 ||
			string(rendered[0].Edits[0].Value) != wantConfig || string(rendered[0].Edits[1].Value) != wantFeatures {
			t.Fatalf("unexpected effective config: %+v", rendered)
		}
	}
	check(`{"auto_repair":{"threshold":0.1}}`, `{"resume":false}`)
	values.Features = map[string]bool{"resume": true}
	values.Values = map[string]any{"auto_repair": map[string]any{"threshold": 0.8}}
	check(`{"auto_repair":{"threshold":0.8}}`, `{"resume":true}`)
	values.Values = map[string]any{"auto_repair": map[string]any{"threshold": 1.1}}
	if _, err := config.Render(pkg, values, manifest.Target{}); err == nil {
		t.Fatal("accepted out-of-range override")
	}
	// Rebuilding from the same directory must exclude the just-generated release.
	next, clean, err := LoadCreatorRecipe(recipe, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	if _, ok := next.recipeMaterials["file:release/dedicated.zip"]; ok {
		t.Fatal("previous bundle staged inside payload")
	}
}

func TestDeclarativeRecipeRejectsInvalidInputs(t *testing.T) {
	for _, tc := range []struct{ old, replace, want string }{
		{"Scripts/main.lua", "scripts/main.lua", "match a regular build input exactly"},
		{"Scripts/main.lua", "Scripts", "match a regular build input exactly"},
		{"Scripts/main.lua", "../main.lua", "entrypoints.lua"},
		{"Scripts/main.lua", "", "entrypoints.lua"},
		{"lua = \"Scripts/main.lua\"\n", "", "entrypoints.lua: required"},
		{"Scripts/main.lua", ".hidden/main.lua", "starting with a dot"},
		{"default = false", "default = 0", "creator recipe"},
		{"default = false", "typo = false", "creator recipe"},
		{"default = 0.1", "default = 1.1", "validate config"},
		{"min = 0", "min = false", "compile schema"},
		{"target = \"dedicated\"", "target = \"Mods/Custom\"", "mod.target"},
		{"target = \"dedicated\"", "target = [\"client\", \"client\"]", "mod.target"},
		{"target = \"dedicated\"", "target = []", "mod.target"},
		{"target = \"dedicated\"", "target = 1", "mod.target"},
		{"mod_loader =", "client_exes = [\"" + strings.Repeat("a", 64) + "\"]\nmod_loader =", "only for a mod with target \"client\""},
		{"native = \"native/production.dll\"\n", "", "undeclared DLL or program \"native/production.dll\""},
		{"license = \"MIT\"", "replaces = [\"../Old\"]", "mod.replaces[0]"},
		{"license = \"MIT\"", "replaces = [\"Old\", \"OLD\"]", "mod.replaces[1]: duplicate"},
		{"license = \"MIT\"", "replaces = [\"Keybinds\"]", "mod.replaces[0]"},
		{"license = \"MIT\"", "replaces = [\"\"]", "mod.replaces[0]"},
		{"license = \"MIT\"", "replaces = \"Old\"", "creator recipe"},
	} {
		t.Run(tc.replace, func(t *testing.T) {
			filename, input, opts := compactRecipeFixture(t)
			mustWrite(t, filename, []byte(strings.Replace(compactRecipe, tc.old, tc.replace, 1)))
			_, done, err := LoadCreatorRecipe(filename, input, opts)
			if done != nil {
				done()
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
	filename, input, opts := compactRecipeFixture(t)
	mustWrite(t, filepath.Join(input, "MTMOD-RUNTIME.JSON"), nil)
	if _, _, err := LoadCreatorRecipe(filename, input, opts); err == nil || !strings.Contains(err.Error(), "collides with reserved runtime descriptor") {
		t.Fatalf("accepted reserved file collision: %v", err)
	}
	// A program under another name.
	filename, input, opts = compactRecipeFixture(t)
	mustWrite(t, filepath.Join(input, "skin.pak"), []byte("MZ\x90"))
	if _, _, err := LoadCreatorRecipe(filename, input, opts); err == nil || !strings.Contains(err.Error(), `undeclared DLL or program "skin.pak"`) {
		t.Fatalf("accepted a hidden program: %v", err)
	}
}

func TestDeclarativeTargets(t *testing.T) {
	digest := strings.Repeat("AB", 32)
	for _, tc := range []struct {
		target, path, descriptor string
		manifest                 []string
	}{
		{"", "dedicated", `"dedicated"`, nil},
		{`target = "dedicated"`, "dedicated", `"dedicated"`, nil},
		{`target = ["dedicated"]`, "dedicated", `"dedicated"`, nil},
		{`target = "client"`, "client", `"client"`, []string{"client"}},
		{`target = ["dedicated", "client"]`, "dedicated", `["dedicated","client"]`, []string{"dedicated", "client"}},
	} {
		t.Run(tc.target, func(t *testing.T) {
			filename, input, opts := compactRecipeFixture(t)
			recipe := strings.Replace(compactRecipe, `target = "dedicated"`, tc.target, 1)
			if tc.manifest != nil {
				recipe = strings.Replace(recipe, "mod_loader =", "client_exes = [\""+digest+"\"]\nmod_loader =", 1)
			}
			mustWrite(t, filename, []byte(recipe))
			spec, cleanup, err := LoadCreatorRecipe(filename, input, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			data, err := os.ReadFile(spec.Artifacts[0].PackageManifest)
			if err != nil {
				t.Fatal(err)
			}
			pkg, err := manifest.ParsePackage(data)
			if err != nil {
				t.Fatal(err)
			}
			if spec.Artifacts[0].PackagePath != tc.path || !slices.Equal(pkg.Targets, tc.manifest) {
				t.Fatalf("path %q, targets %q", spec.Artifacts[0].PackagePath, pkg.Targets)
			}
			if tc.manifest != nil && !slices.Equal(pkg.TestedClientEXEs, []string{strings.ToLower(digest)}) {
				t.Fatalf("tested client EXEs %q", pkg.TestedClientEXEs)
			}
			raw, err := os.ReadFile(filepath.Join(spec.Artifacts[0].SourceRoot, "payload", runtimeDescriptor))
			if err != nil {
				t.Fatal(err)
			}
			var descriptor struct{ Target any }
			if err := json.Unmarshal(raw, &descriptor); err != nil {
				t.Fatal(err)
			}
			if got, _ := json.Marshal(descriptor.Target); string(got) != tc.descriptor {
				t.Fatalf("descriptor target %s", got)
			}
		})
	}
}

func TestDeclarativeNativeReloadContract(t *testing.T) {
	for _, tc := range []struct {
		name, native, contract, symbol string
		valid                          bool
	}{
		{"valid", "native/production.dll", "stateless-sampler-v1", "mt_production_sample", true},
		{"missing-native", "", "stateless-sampler-v1", "mt_production_sample", false},
		{"unknown-contract", "native/production.dll", "unknown", "mt_production_sample", false},
		{"invalid-symbol", "native/production.dll", "stateless-sampler-v1", "mt.sample", false},
		{"missing-symbol", "native/production.dll", "stateless-sampler-v1", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filename, input, opts := compactRecipeFixture(t)
			recipe := strings.Replace(compactRecipe, `native = "native/production.dll"`, `native = "`+tc.native+`"`, 1)
			recipe += "\n[native_reload]\ncontract = \"" + tc.contract + "\"\nsymbol = \"" + tc.symbol + "\"\n"
			mustWrite(t, filename, []byte(recipe))
			spec, cleanup, err := LoadCreatorRecipe(filename, input, opts)
			if cleanup != nil {
				defer cleanup()
			}
			if (err == nil) != tc.valid {
				t.Fatalf("got %v, valid %v", err, tc.valid)
			}
			if !tc.valid {
				return
			}
			data, err := os.ReadFile(filepath.Join(spec.Artifacts[0].SourceRoot, "payload", runtimeDescriptor))
			if err != nil {
				t.Fatal(err)
			}
			var descriptor struct {
				NativeReload *nativeReload `json:"native_reload"`
			}
			if err := json.Unmarshal(data, &descriptor); err != nil {
				t.Fatal(err)
			}
			if descriptor.NativeReload == nil || descriptor.NativeReload.Contract != tc.contract || descriptor.NativeReload.Symbol != tc.symbol {
				t.Fatalf("descriptor: %s", data)
			}
		})
	}
}
