package commands

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

// checkData asserts that the operator's file is untouched and that the journal
// claims nothing below the data root.
func checkData(t *testing.T, project, file string, before os.FileInfo) {
	t.Helper()
	after, err := os.Stat(file)
	if err != nil {
		t.Fatalf("mod data lost: %v", err)
	}
	if string(mustRead(t, file)) != "operator data" || !after.ModTime().Equal(before.ModTime()) || after.Mode() != before.Mode() {
		t.Fatal("mod data changed")
	}
	index, err := ownership.Load(filepath.Join(filepath.Dir(project), ".mtpm", "ownership.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, claim := range index.Claims {
		if strings.HasPrefix(claim.Path, ownership.DataRoot) {
			t.Fatalf("journal claims mod data: %+v", claim)
		}
	}
}

func TestRuntimeDataDirectoryBelongsToOperator(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	svc.Consent = func(string) (bool, error) { return true, nil }
	data := filepath.Join(filepath.Dir(project), filepath.FromSlash(ownership.DataRoot), fixtureID)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(data); err != nil || !info.IsDir() {
		t.Fatalf("data directory missing after install: %v", err)
	}
	// Every later install restores a directory the operator deleted.
	for _, locked := range []bool{true, false} {
		if err := os.Remove(data); err != nil {
			t.Fatal(err)
		}
		if err := svc.Install(t.Context(), project, locked); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(data); err != nil || !info.IsDir() {
			t.Fatalf("install --locked=%t did not restore the data directory: %v", locked, err)
		}
	}
	file := filepath.Join(data, "nested", "state.tsv")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("operator data"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name string
		run  func() error
	}{
		{"locked install", func() error { return svc.Install(t.Context(), project, true) }},
		{"install", func() error { return svc.Install(t.Context(), project, false) }},
		{"doctor", func() error { return svc.Doctor(project) }},
		{"update", func() error { return svc.UpdateTo(t.Context(), project, fixtureID, "1.1.0") }},
		{"doctor after update", func() error { return svc.Doctor(project) }},
		{"remove", func() error { return svc.Remove(t.Context(), project, fixtureID) }},
		{"reinstall over data", func() error { return addRuntimeFixture(t, svc, project) }},
		{"uninstall", func() error { return svc.Uninstall(t.Context(), project) }},
		{"prune", func() error { return svc.Prune(t.Context(), project, false) }},
	} {
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		checkData(t, project, file, before)
	}
}

func TestRuntimeUnusableDataPathChangesNothing(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	dir := filepath.Dir(project)
	if err := os.MkdirAll(filepath.Join(dir, "mtmod"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(ownership.DataRoot)), []byte("operator file"), 0600); err != nil {
		t.Fatal(err)
	}
	before := mustRead(t, project)
	if err := addRuntimeFixture(t, svc, project); err == nil {
		t.Fatal("installed with a file in place of the data root")
	}
	if string(mustRead(t, project)) != string(before) {
		t.Fatal("failed add changed project")
	}
	if _, err := os.Stat(filepath.Join(dir, "MotorTown", "Binaries", "Win64", "dwmapi.dll")); !os.IsNotExist(err) {
		t.Fatal("failed add wrote runtime")
	}
}

func TestRuntimeDependenciesSkipPackagesTheHostDoesNotStart(t *testing.T) {
	pkg := func(id, loader string, dependencies ...string) install.Package {
		m := manifest.PackageManifest{ID: id, Engine: manifest.Engine{ModLoader: loader}, Dependencies: map[string]string{}}
		for _, dependency := range dependencies {
			m.Dependencies[dependency] = "1.0.0"
		}
		return install.Package{Archive: install.VerifiedArchive{Manifest: m}}
	}
	got := runtimeDependencies([]install.Package{
		pkg("base", "1.x"),
		pkg("assets", "", "base"),
		pkg("direct", "1.x", "base"),
		pkg("through", "1.x", "assets"),
		pkg("chain", "1.x", "direct"),
	})
	want := map[string][]string{"direct": {"base"}, "through": {"base"}, "chain": {"direct"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dependencies = %v", got)
	}
}
