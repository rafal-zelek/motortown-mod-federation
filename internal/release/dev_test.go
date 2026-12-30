package release

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const devRecipe = `[mod]
id = "you.hello"
name = "Hello"
version = "0.1.0"
repository = "you/hello"
[compatibility]
mod_loader = "1.x"
[entrypoints]
lua = "Scripts/main.lua"
[config]
message = { type = "string", default = "hi" }
`

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		name = filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// A working copy is packed like mtmod bundle does it, without a Git commit, a
// scan or anything left behind.
func TestPackDev(t *testing.T) {
	t.Setenv("MOTORTOWN_VT_API_KEY", "must-not-be-used")
	repo := t.TempDir()
	writeFiles(t, repo, map[string]string{"creator-release.toml": devRecipe + "[bundle]\n", "mod/Scripts/main.lua": "-- one"})
	recipe := filepath.Join(repo, "creator-release.toml")
	if _, err := PackDev(t.Context(), recipe, filepath.Join(repo, "mod")); err == nil {
		t.Fatal("an unknown recipe table was accepted")
	}
	writeFiles(t, repo, map[string]string{"creator-release.toml": devRecipe})
	packages, err := PackDev(t.Context(), recipe, filepath.Join(repo, "mod"))
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 1 || packages[0].Manifest.ID != "you.hello" || packages[0].Manifest.Version != "0.1.0-dev" {
		t.Fatalf("packages %+v", packages)
	}
	reader, err := zip.NewReader(bytes.NewReader(packages[0].Archive), int64(len(packages[0].Archive)))
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		file, err := reader.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if read("payload/Scripts/main.lua") != "-- one" || !strings.Contains(read("payload/mtmod-runtime.json"), `"0.1.0-dev"`) || !strings.Contains(read("effective-config.json"), `"hi"`) {
		t.Fatal("unexpected package content")
	}
	entries, err := os.ReadDir(repo)
	if err != nil || len(entries) != 2 {
		t.Fatalf("the working copy changed: %v %v", entries, err)
	}
}

func TestPackDevSeveralMods(t *testing.T) {
	repo := t.TempDir()
	mod := func(id, target string) string {
		return "[[mods]]\nid = \"" + id + "\"\nname = \"x\"\ntarget = \"" + target + "\"\n[mods.compatibility]\nmod_loader = \"1.x\"\n[mods.entrypoints]\nlua = \"Scripts/main.lua\"\n"
	}
	writeFiles(t, repo, map[string]string{
		"creator-release.toml":         "version = \"1.0.0\"\nrepository = \"you/mods\"\n" + mod("you.a", "client") + mod("you.b", "dedicated"),
		"build/you.a/Scripts/main.lua": "", "build/you.b/Scripts/main.lua": "",
	})
	packages, err := PackDev(t.Context(), filepath.Join(repo, "creator-release.toml"), filepath.Join(repo, "build"))
	if err != nil || len(packages) != 2 {
		t.Fatalf("%+v, %v", packages, err)
	}
	for _, pkg := range packages {
		if pkg.Artifact.PackageID != pkg.Manifest.ID {
			t.Fatalf("artifact of %s describes %s", pkg.Manifest.ID, pkg.Artifact.PackageID)
		}
	}
}
