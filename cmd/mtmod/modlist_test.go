package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func listedRecipe(version string, mods ...string) string {
	text := "version = \"" + version + "\"\nrepository = \"acme/mods\"\n"
	for _, mod := range mods {
		id, extra, _ := strings.Cut(mod, " ")
		text += "[[mods]]\nid = \"" + id + "\"\nname = \"" + id + "\"\n" + extra +
			"\n[mods.compatibility]\nmod_loader = \"1.x\"\n[mods.entrypoints]\nlua = \"Scripts/main.lua\"\n"
	}
	return text
}

// Several mods are one release: one tag, one version, one package per mod. A
// mod added later does not disturb the path of the first one.
func TestModListRelease(t *testing.T) {
	work := t.TempDir()
	single := filepath.Join(work, "single.toml")
	list := filepath.Join(work, "list.toml")
	writeTree(t, work, map[string]string{
		"single.toml": "[mod]\nid = \"acme.a\"\nname = \"A\"\nversion = \"1.0.0\"\nrepository = \"acme/mods\"\n" +
			"[compatibility]\nmod_loader = \"1.x\"\n[entrypoints]\nlua = \"Scripts/main.lua\"\n",
		"one/Scripts/main.lua":        "return 1\n",
		"two/acme.a/Scripts/main.lua": "return 1\n",
		"two/acme.b/Scripts/main.lua": "return 2\n",
	})
	bundle := func(recipe, input, output, version, previous string) (release.Verified, error) {
		spec, cleanup, err := release.LoadCreatorRecipe(recipe, filepath.Join(work, input), release.RecipeOptions{
			Version: version, Commit: strings.Repeat("a", 40), PreviousRelease: previous, VT: "off",
		})
		if err != nil {
			return release.Verified{}, err
		}
		defer cleanup()
		result, err := release.Bundle(t.Context(), spec.RecipeInputDir(), spec, release.BundleOptions{OutputDir: filepath.Join(work, output)})
		if err != nil {
			return release.Verified{}, err
		}
		return release.Verify(result.ReleaseRootPath)
	}
	if _, err := bundle(single, "one", "v1", "", ""); err != nil {
		t.Fatal(err)
	}

	// Without package_path the first mod would move from dedicated to acme.a.
	writeTree(t, work, map[string]string{"list.toml": listedRecipe("1.1.0", "acme.a", "acme.b")})
	if _, err := bundle(list, "two", "moved", "", filepath.Join(work, "v1")); err == nil || !strings.Contains(err.Error(), "moved") {
		t.Fatalf("moved package path: %v", err)
	}
	writeTree(t, work, map[string]string{"list.toml": listedRecipe("1.1.0", `acme.a package_path = "dedicated"`, "acme.b")})
	verified, err := bundle(list, "two", "v11", "", filepath.Join(work, "v1"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, artifact := range verified.Root.Artifacts {
		got = append(got, artifact.PackageID+"@"+artifact.Version+" "+artifact.PackagePath)
	}
	slices.Sort(got)
	if want := "acme.a@1.1.0 dedicated,acme.b@1.1.0 acme.b"; verified.Root.Tag != "v1.1.0" || strings.Join(got, ",") != want {
		t.Fatalf("%s %v", verified.Root.Tag, got)
	}

	history, err := release.LoadRecipeHistory(list, "")
	if err != nil || history.PackageID != "" || len(history.Mods) != 2 || history.Mods[1].Folder != "acme.b" {
		t.Fatalf("history %+v, %v", history, err)
	}
}

func TestModListRejects(t *testing.T) {
	for name, test := range map[string]struct{ recipe, files, want string }{
		"own version":  {listedRecipe("1.0.0", `acme.a version = "2.0.0"`), "", "released together"},
		"twice":        {listedRecipe("1.0.0", "acme.a", "acme.a"), "", "duplicate package ID"},
		"empty":        {"version = \"1.0.0\"\nmods = []\n", "", "at least one"},
		"both forms":   {listedRecipe("1.0.0", "acme.a") + "[mod]\nid = \"x\"\n", "", "strict mode"},
		"stray file":   {listedRecipe("1.0.0", "acme.a"), "notes.txt", "undeclared bundle input"},
		"foreign DLL":  {listedRecipe("1.0.0", "acme.a"), "acme.a/x.dll", "undeclared DLL"},
		"reserved":     {listedRecipe("1.0.0", "acme.a"), "acme.a/mtmod-runtime.json", "reserved"},
		"missing file": {listedRecipe("1.0.0", "acme.b"), "", "package acme.b"},
	} {
		t.Run(name, func(t *testing.T) {
			work := t.TempDir()
			writeTree(t, work, map[string]string{"creator-release.toml": test.recipe, "in/acme.a/Scripts/main.lua": "return 1\n"})
			if test.files != "" {
				writeTree(t, work, map[string]string{"in/" + test.files: "x"})
			}
			_, cleanup, err := release.LoadCreatorRecipe(filepath.Join(work, "creator-release.toml"), filepath.Join(work, "in"),
				release.RecipeOptions{Commit: strings.Repeat("a", 40)})
			if err == nil {
				cleanup()
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want %q", err, test.want)
			}
		})
	}
}
