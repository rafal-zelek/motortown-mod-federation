package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func TestCreatorInitAndBundleCompactRecipe(t *testing.T) {
	t.Chdir(t.TempDir())
	// A checkout with local origin metadata is enough in a Git-free runner.
	t.Setenv("PATH", t.TempDir())
	for _, name := range []string{".git", "dist/Scripts"} {
		if err := os.MkdirAll(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		".git/HEAD": strings.Repeat("a", 40) + "\n",
		".git/config": "[remote \"upstream\"]\n  url = https://github.com/wrong/repo\n" +
			"[remote \"origin\"]\n  url = git@github.com:demo/mod.git\n",
		"dist/Scripts/main.lua": "return {}\n",
	} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(args ...string) error { return run(context.Background(), args, io.Discard, io.Discard) }
	if err := call("release", "init", "--package-id", "demo.mod", "--name", "Demo", "--lua", "Scripts/main.lua"); err != nil {
		t.Fatal(err)
	}
	if err := call("bundle", "dist"); err != nil {
		t.Fatal(err)
	}
	root, err := release.Inspect(filepath.Join("dist", "release"))
	if err != nil {
		t.Fatal(err)
	}
	if root.Repository != "https://github.com/demo/mod" || root.Tag != "v0.1.0" || len(root.Artifacts) != 1 ||
		root.Artifacts[0].PackagePath != "dedicated" || root.Artifacts[0].PackageID != "demo.mod" {
		t.Fatalf("unexpected compact bundle: %+v", root)
	}
}

func TestReleaseInitTargets(t *testing.T) {
	for target, want := range map[string]string{
		"client":           `target = 'client'`,
		"dedicated,client": `target = ['dedicated', 'client']`,
	} {
		recipe := filepath.Join(t.TempDir(), "creator-release.toml")
		args := []string{"release", "init", "--file", recipe, "--package-id", "demo.mod", "--lua", "Scripts/main.lua", "--target", target}
		if err := run(context.Background(), args, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(recipe); err != nil || !strings.Contains(string(data), want+"\n") {
			t.Fatalf("%s: %v\n%s", target, err, data)
		}
	}
}
