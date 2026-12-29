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
	t.Setenv("MTMOD_TRUSTED_KEYRING", "")
	t.Setenv("MTMOD_SIGNING_KEY_FILE", "")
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
	if err := call("bundle", "dist", "--unsigned"); err != nil {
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
