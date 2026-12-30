package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

func TestReleaseInitWritesLoaderRequirement(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := run(context.Background(), []string{"release", "init", "--package-id", "demo.mod", "--lua", "Scripts/main.lua"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("creator-release.toml")
	if err != nil || !strings.Contains(string(data), "[compatibility]\nmod_loader = '1.x'\n") {
		t.Fatalf("%v\n%s", err, data)
	}
}

// A mod under mtmod/mods is started by the Lua host, which skips one without a
// loader requirement.
func TestRecipeAndManifestWithoutLoaderRequirementAreRefused(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("dist/Scripts", 0700); err != nil {
		t.Fatal(err)
	}
	pkg, err := manifest.CanonicalPackage(manifest.PackageManifest{
		Schema: "motortown/package/v1", ID: "demo.mod", Version: "0.1.0", Engine: manifest.Engine{Game: "MotorTown"},
		ManagedPaths: []manifest.ManagedPath{{Source: "payload", Target: "mtmod/mods/demo.mod", Strategy: "directory"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"dist/Scripts/main.lua": "return {}\n",
		"mod.toml":              string(pkg),
		"creator-release.toml": "[mod]\nid = 'demo.mod'\nname = 'Demo'\nversion = '0.1.0'\nrepository = 'demo/mod'\n" +
			"[entrypoints]\nlua = 'Scripts/main.lua'\n",
	} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"validate", "mod.toml"},
		{"bundle", "dist", "--commit", strings.Repeat("a", 40)},
	} {
		err := run(context.Background(), args, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), `add mod_loader = "1.x" under [compatibility]`) {
			t.Errorf("%s: %v", args[0], err)
		}
	}
}
