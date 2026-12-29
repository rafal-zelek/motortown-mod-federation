package release

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const sampleRecipe = `schema = "motortown/creator/v1"
[release]
repository = "example/mods"
version = "1.0.0"
tag_prefix = "mods-v"
[bundle]
sign = "required"
vt = "off"
[defaults]
license = "MIT"
[defaults.engine]
game = "MotorTown"
[ignore_members]
"prod.zip" = ["legacy.json"]
"dev.zip" = ["legacy.json"]
[[packages]]
path = "core"
[packages.manifest]
id = "test.core"
[[packages.manifest.managed_paths]]
source = "game"
target = "mods/core"
strategy = "directory"
[[packages.files]]
input = "prod.zip"
also_from = ["dev.zip"]
source = "runtime/"
target = "game/"
[[packages]]
path = "manager"
depends_on = ["core"]
[packages.manifest]
id = "test.manager"
[[packages.manifest.managed_paths]]
source = "entry.txt"
target = "mods/entry.txt"
strategy = "file"
[[packages.files]]
source = "launcher.txt"
target = "entry.txt"
`

func creatorZIP(t *testing.T, filename, content string, extra bool) {
	t.Helper()
	out, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(out)
	entries := map[string]string{"runtime/data.bin": content, "legacy.json": "{}"}
	if extra {
		entries["unassigned.dat"] = "?"
	}
	for name, value := range entries {
		h := &zip.FileHeader{Name: name}
		h.SetMode(0644)
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func creatorFixture(t *testing.T) (string, string, RecipeOptions) {
	t.Helper()
	work := t.TempDir()
	input := filepath.Join(work, "dist")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"prod.zip", "dev.zip"} {
		creatorZIP(t, filepath.Join(input, name), "bytes", false)
	}
	mustWrite(t, filepath.Join(work, "launcher.txt"), []byte("launch"))
	recipe := filepath.Join(work, "creator-release.toml")
	mustWrite(t, recipe, []byte(sampleRecipe))
	key, ring := testKey(t)
	ringFile := filepath.Join(work, "trusted.json")
	data, err := json.Marshal(ring)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, ringFile, data)
	return recipe, input, RecipeOptions{Commit: strings.Repeat("a", 40), Keyring: ringFile, KeyFile: key}
}

func TestRecipeCreatesAndVerifiesPreviousRelease(t *testing.T) {
	recipe, input, opts := creatorFixture(t)
	spec, cleanup, err := LoadCreatorRecipe(recipe, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if spec.Release.Tag != "mods-v1.0.0" || len(spec.Artifacts) != 2 || len(spec.recipeMaterials) != 3 {
		t.Fatalf("unexpected normalized release: %+v", spec)
	}
	core, err := os.ReadFile(filepath.Join(spec.Artifacts[0].SourceRoot, "game", "data.bin"))
	if err != nil || string(core) != "bytes" {
		t.Fatalf("payload: %q, %v", core, err)
	}
	pkg, err := readPackage(spec.Artifacts[1].PackageManifest)
	if err != nil || pkg.Dependencies["test.core"] != "1.0.0" || pkg.License != "MIT" {
		t.Fatalf("manifest: %+v %v", pkg, err)
	}
	out := filepath.Join(t.TempDir(), "release")
	_, err = Bundle(context.Background(), spec.RecipeInputDir(), spec, BundleOptions{KeyFile: opts.KeyFile, OutputDir: out})
	if err != nil {
		t.Fatal(err)
	}
	opts.PreviousRelease = out
	opts.Version = "1.0.1"
	next, done, err := LoadCreatorRecipe(recipe, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	for _, a := range next.Artifacts {
		previous, err := readPackage(a.Previous)
		if err != nil || previous.Version != "1.0.0" {
			t.Fatalf("previous %s: %v", a.PackagePath, err)
		}
	}
	if _, err = Validate(next, BundleOptions{}); err != nil {
		t.Fatal(err)
	}
	opts.Version = "0.9.9"
	if _, _, err = LoadCreatorRecipe(recipe, input, opts); err == nil {
		t.Fatal("accepted older version")
	}
	mustWrite(t, filepath.Join(out, "core.zip"), []byte("mutated"))
	opts.Version = "1.0.2"
	if _, _, err = LoadCreatorRecipe(recipe, input, opts); err == nil {
		t.Fatal("accepted unsigned baseline bytes")
	}
}

func TestRecipeRejectsConflictingAndUnassignedInputs(t *testing.T) {
	recipe, input, opts := creatorFixture(t)
	reject := func(expected string) {
		t.Helper()
		_, done, err := LoadCreatorRecipe(recipe, input, opts)
		if done != nil {
			done()
		}
		if err == nil || !strings.Contains(err.Error(), expected) {
			t.Fatalf("wanted %q, got %v", expected, err)
		}
	}
	creatorZIP(t, filepath.Join(input, "dev.zip"), "bytex", false)
	reject("differs")
	creatorZIP(t, filepath.Join(input, "dev.zip"), "bytes", true)
	reject("undeclared archive member")
	creatorZIP(t, filepath.Join(input, "dev.zip"), "bytes", false)
	extra := filepath.Join(input, "stray.zip")
	mustWrite(t, extra, []byte("other"))
	reject("undeclared bundle input")
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, recipe, []byte(strings.Replace(sampleRecipe, "source = \"launcher.txt\"", "source = \"../outside\"", 1)))
	reject("unsafe path")
}

func TestRecipeDoesNotCopySigningKeysOrFollowExternalLinks(t *testing.T) {
	recipe, input, opts := creatorFixture(t)
	opts.KeyFile = filepath.Join(filepath.Dir(recipe), "launcher.txt")
	_, done, err := LoadCreatorRecipe(recipe, input, opts)
	if done != nil {
		done()
	}
	if err == nil || !strings.Contains(err.Error(), "signing key") {
		t.Fatalf("key bound as an ordinary input: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	link := filepath.Join(filepath.Dir(recipe), "outside")
	if err := os.Symlink(filepath.Dir(opts.Keyring)+"/../", link); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, recipe, []byte(strings.Replace(sampleRecipe, "source = \"launcher.txt\"", "source = \"outside/missing\"", 1)))
	if _, _, err := LoadCreatorRecipe(recipe, input, opts); err == nil {
		t.Fatal("accepted external link")
	}
}

func TestRecipeRawInputExcludesOutputAndRejectsNestedReleases(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "dist")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(input, "artifact.bin"), []byte("payload"))
	filename := filepath.Join(dir, "creator-release.toml")
	raw := `schema="motortown/creator/v1"
[release]
repository="example/mods"
version="1.0.0"
[bundle]
sign="off"
vt="off"
[[packages]]
path="pkg"
[packages.manifest]
id="test.pkg"
[[packages.manifest.managed_paths]]
source="payload"
target="game"
strategy="directory"
[[packages.files]]
input="."
source="."
target="payload"
`
	mustWrite(t, filename, []byte(raw))
	opts := RecipeOptions{Commit: strings.Repeat("a", 40)}
	spec, clean, err := LoadCreatorRecipe(filename, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	if _, err := Bundle(context.Background(), spec.RecipeInputDir(), spec, BundleOptions{Unsigned: true}); err != nil {
		t.Fatal(err)
	}
	second, done, err := LoadCreatorRecipe(filename, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if len(second.recipeMaterials) != 1 {
		t.Fatalf("nested release consumed as payload: %v", second.recipeMaterials)
	}
	if _, err := Validate(second, BundleOptions{}); err != nil {
		t.Fatal(err)
	}
	opts.OutputDir = filepath.Join(dir, "another-release")
	if _, cleanup, err := LoadCreatorRecipe(filename, input, opts); err == nil {
		cleanup()
		t.Fatal("would include a previous release in new output")
	}
}
