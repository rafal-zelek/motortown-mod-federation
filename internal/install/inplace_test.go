package install

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

const demoRoot = "mtmod/mods/test.demo"

func demo(t *testing.T, files map[string]string) Package {
	t.Helper()
	payload := map[string]string{}
	for name, content := range files {
		payload["payload/"+name] = content
	}
	mapping := []manifest.ManagedPath{{Source: "payload", Target: demoRoot, Strategy: ownership.Directory}}
	return Package{Archive: fixture(t, "test.demo", mapping, payload), Dev: "/work/demo"}
}

// syncDemo runs one transaction and returns the new index and the changed files.
func syncDemo(t *testing.T, root string, index ownership.Index, inPlace bool, pkg Package) (ownership.Index, []string, error) {
	t.Helper()
	tx, err := Begin(t.Context(), Target{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	tx.InPlace = inPlace
	next, _, err := tx.Prepare([]Package{pkg}, nil, index)
	if err != nil {
		return index, nil, err
	}
	changed := tx.Changed()
	if err := tx.Commit(nil); err != nil {
		return index, nil, err
	}
	return next, changed, nil
}

func consistent(t *testing.T, root string, index ownership.Index) {
	t.Helper()
	drift, err := ownership.Drift(root, index)
	if err != nil || len(drift) != 0 {
		t.Fatalf("drift %v, %v", drift, err)
	}
}

func TestInPlaceTouchesOnlyChangedFiles(t *testing.T) {
	root := temp(t)
	first := map[string]string{"Scripts/main.lua": "one", "Scripts/old/gone.lua": "gone", "native/a.dll": "dll"}
	index, _, err := syncDemo(t, root, ownership.Index{}, false, demo(t, first))
	if err != nil {
		t.Fatal(err)
	}
	if index.Dev["test.demo"] != "/work/demo" {
		t.Fatalf("the index does not mark the working copy: %+v", index.Dev)
	}
	dll := filepath.Join(root, demoRoot, "native/a.dll")
	before, err := os.Stat(dll)
	if err != nil {
		t.Fatal(err)
	}
	// The mod's own log is not in the way.
	put(t, filepath.Join(root, demoRoot, "Scripts/debug.log"), "log")
	second := map[string]string{"Scripts/main.lua": "two", "Scripts/new/part.lua": "part", "native/a.dll": "dll"}
	index, changed, err := syncDemo(t, root, index, true, demo(t, second))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{demoRoot + "/Scripts/main.lua", demoRoot + "/Scripts/new/part.lua", demoRoot + "/Scripts/old/gone.lua"}; !slices.Equal(changed, want) {
		t.Fatalf("changed %v", changed)
	}
	wantFile(t, filepath.Join(root, demoRoot, "Scripts/main.lua"), "two")
	wantFile(t, filepath.Join(root, demoRoot, "Scripts/new/part.lua"), "part")
	wantFile(t, filepath.Join(root, demoRoot, "Scripts/debug.log"), "log")
	absent(t, filepath.Join(root, demoRoot, "Scripts/old"))
	after, err := os.Stat(dll)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("an unchanged DLL was replaced: %v", err)
	}
	if err := os.Remove(filepath.Join(root, demoRoot, "Scripts/debug.log")); err != nil {
		t.Fatal(err)
	}
	consistent(t, root, index)
	index, changed, err = syncDemo(t, root, index, true, demo(t, second))
	if err != nil || len(changed) != 0 {
		t.Fatalf("an unchanged copy changed %v, %v", changed, err)
	}
	// The ordinary install still accepts the result.
	if _, _, err := syncDemo(t, root, index, false, demo(t, first)); err != nil {
		t.Fatal(err)
	}
}

func TestInPlaceProtectsForeignFiles(t *testing.T) {
	root := temp(t)
	index, _, err := syncDemo(t, root, ownership.Index{}, false, demo(t, map[string]string{"a.lua": "one", "b.lua": "one"}))
	if err != nil {
		t.Fatal(err)
	}
	refused := func(files map[string]string) {
		t.Helper()
		var modified *ModifiedError
		if _, _, err := syncDemo(t, root, index, true, demo(t, files)); !errors.As(err, &modified) {
			t.Fatalf("got %v", err)
		}
	}
	put(t, filepath.Join(root, demoRoot, "a.lua"), "by hand")
	refused(map[string]string{"a.lua": "two", "b.lua": "one"})
	refused(map[string]string{"b.lua": "one"})
	refused(map[string]string{"a.lua": "one", "b.lua": "one"})
	wantFile(t, filepath.Join(root, demoRoot, "a.lua"), "by hand")
	put(t, filepath.Join(root, demoRoot, "a.lua"), "one")
	put(t, filepath.Join(root, demoRoot, "c.lua"), "by hand")
	refused(map[string]string{"a.lua": "one", "b.lua": "one", "c.lua": "two"})
	// Someone already copied the new files there.
	put(t, filepath.Join(root, demoRoot, "c.lua"), "two")
	index, _, err = syncDemo(t, root, index, true, demo(t, map[string]string{"a.lua": "one", "b.lua": "one", "c.lua": "two"}))
	if err != nil {
		t.Fatal(err)
	}
	consistent(t, root, index)
}

func TestInPlaceRefusesFilesInUse(t *testing.T) {
	root := temp(t)
	index, _, err := syncDemo(t, root, ownership.Index{}, false, demo(t, map[string]string{"a.lua": "one", "a.dll": "one"}))
	if err != nil {
		t.Fatal(err)
	}
	probe := inUse
	defer func() { inUse = probe }()
	inUse = func(name string) bool { return filepath.Ext(name) == ".dll" }
	var busy *InUseError
	if _, _, err := syncDemo(t, root, index, true, demo(t, map[string]string{"a.lua": "two", "a.dll": "two"})); !errors.As(err, &busy) || busy.Path != demoRoot+"/a.dll" {
		t.Fatalf("got %v", err)
	}
	wantFile(t, filepath.Join(root, demoRoot, "a.lua"), "one")
	consistent(t, root, index)
	if _, _, err := syncDemo(t, root, index, true, demo(t, map[string]string{"a.lua": "two", "a.dll": "one"})); err != nil {
		t.Fatal(err)
	}
	wantFile(t, filepath.Join(root, demoRoot, "a.lua"), "two")
}

// An empty folder in the package has nothing to lose.
func TestReinstallWithEmptyFolder(t *testing.T) {
	root := temp(t)
	index, _, err := syncDemo(t, root, ownership.Index{}, false, demo(t, map[string]string{"a.lua": "one"}))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, demoRoot, "native/deeper"), 0755); err != nil {
		t.Fatal(err)
	}
	consistent(t, root, index)
	if index, _, err = syncDemo(t, root, index, false, demo(t, map[string]string{"a.lua": "two"})); err != nil {
		t.Fatal(err)
	}
	consistent(t, root, index)
}

func TestDevMarkFollowsThePackage(t *testing.T) {
	root := temp(t)
	files := map[string]string{"a.lua": "one"}
	index, _, err := syncDemo(t, root, ownership.Index{}, false, demo(t, files))
	if err != nil {
		t.Fatal(err)
	}
	released := demo(t, files)
	released.Dev = ""
	if index, _, err = syncDemo(t, root, index, false, released); err != nil || len(index.Dev) != 0 {
		t.Fatalf("a release is still marked: %v, %v", index.Dev, err)
	}
}

func TestHotReloadCopiesAreNobodysBusiness(t *testing.T) {
	root := temp(t)
	files := map[string]string{"Scripts/main.lua": "one", "native/a.dll": "dll"}
	index, _, err := syncDemo(t, root, ownership.Index{}, false, demo(t, files))
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(root, demoRoot, "native/a.mtmod-1.dll")
	put(t, copied, "older dll")
	consistent(t, root, index)

	// The folder of a mod that did not change stays where it is: the game may run.
	index, changed, err := syncDemo(t, root, index, false, demo(t, files))
	if err != nil || slices.Contains(changed, demoRoot) {
		t.Fatalf("changed %v, %v", changed, err)
	}
	if _, err := os.Stat(copied); err != nil {
		t.Fatal(err)
	}
	// An update replaces the folder, with the copies.
	files["native/a.dll"] = "new dll"
	if index, _, err = syncDemo(t, root, index, false, demo(t, files)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(copied); !os.IsNotExist(err) {
		t.Fatalf("the update left the copy: %v", err)
	}
	consistent(t, root, index)

	// A removal does not keep it as a file of the user.
	put(t, copied, "older dll")
	tx, err := Begin(t.Context(), Target{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, warnings, err := tx.Prepare(nil, []string{"test.demo"}, index); err != nil || len(warnings) != 0 {
		t.Fatalf("%v, %v", warnings, err)
	}
	if err := tx.Commit(nil); err != nil {
		t.Fatal(err)
	}
	tx.Close()
	if _, err := os.Stat(filepath.Join(root, demoRoot)); !os.IsNotExist(err) {
		t.Fatalf("the folder stayed: %v", err)
	}

	// No package brings such a name.
	files["native/b.MTMOD-2.dll"] = "dll"
	var territory *ownership.TerritoryError
	if _, _, err := syncDemo(t, root, ownership.Index{}, false, demo(t, files)); !errors.As(err, &territory) {
		t.Fatalf("a package brought a copy: %v", err)
	}
}
