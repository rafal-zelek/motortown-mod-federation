package release

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeclarativeChannelSignedBundle(t *testing.T) {
	for _, tc := range []struct {
		name, tag, pkg, root, signedTag string
		snapshot                        bool
	}{
		{name: "rc", tag: "v9.8.7-rc.2", pkg: "1.0.0-rc.2", root: "9.8.7-rc.2", signedTag: "v9.8.7-rc.2"},
		{name: "snapshot", snapshot: true, pkg: "1.0.0-snapshot.g" + strings.Repeat("a", 40), root: "1.0.0-snapshot.g" + strings.Repeat("a", 40), signedTag: "ci-" + strings.Repeat("a", 40)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filename, input, opts := compactRecipeFixture(t)
			opts.Tag, opts.Snapshot = tc.tag, tc.snapshot
			if err := ResolveRecipeChannel(filename, &opts); err != nil {
				t.Fatal(err)
			}
			spec, cleanup, err := LoadCreatorRecipe(filename, input, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			out := filepath.Join(t.TempDir(), "bundle")
			if _, err := Bundle(context.Background(), spec.RecipeInputDir(), spec, BundleOptions{KeyFile: opts.KeyFile, OutputDir: out}); err != nil {
				t.Fatal(err)
			}
			history, err := LoadRecipeHistory(filename, "", opts.Keyring)
			if err != nil {
				t.Fatal(err)
			}
			verified, err := Verify(filepath.Join(out, RootName), history.Keyring)
			if err != nil {
				t.Fatal(err)
			}
			if verified.Root.Release != tc.root || verified.Root.Tag != tc.signedTag || verified.Packages[0].Version != tc.pkg {
				t.Fatalf("root=%s tag=%s package=%s", verified.Root.Release, verified.Root.Tag, verified.Packages[0].Version)
			}
		})
	}
}

func TestCheckoutCommitWithoutGit(t *testing.T) {
	dir := t.TempDir()
	gitdir := filepath.Join(dir, ".git")
	if err := os.MkdirAll(filepath.Join(gitdir, "refs", "heads"), 0700); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	mustWrite(t, filepath.Join(gitdir, "HEAD"), []byte("ref: refs/heads/main\n"))
	mustWrite(t, filepath.Join(gitdir, "packed-refs"), []byte(sha+" refs/heads/main\n"))
	t.Setenv("PATH", "")
	got, err := CheckoutCommit(dir)
	if err != nil || got != sha {
		t.Fatalf("packed ref: %q, %v", got, err)
	}
	mustWrite(t, filepath.Join(gitdir, "HEAD"), []byte(sha+"\n"))
	got, err = CheckoutCommit(dir)
	if err != nil || got != sha {
		t.Fatalf("detached: %q, %v", got, err)
	}
}

func TestSamePackageVersionRequiresIdenticalContent(t *testing.T) {
	filename, input, opts := compactRecipeFixture(t)
	t.Setenv("SOURCE_DATE_EPOCH", "946684800")
	spec, done, err := LoadCreatorRecipe(filename, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	prior := filepath.Join(t.TempDir(), "prior")
	if _, err := Bundle(context.Background(), spec.RecipeInputDir(), spec, BundleOptions{KeyFile: opts.KeyFile, OutputDir: prior}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "1262304000")
	opts.PreviousRelease = prior
	opts.Tag = "v9.0.0"
	opts.ProductVersion = "9.0.0"
	next, cleanup, err := LoadCreatorRecipe(filename, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	sameDir := filepath.Join(t.TempDir(), "same")
	if _, err := Bundle(context.Background(), next.RecipeInputDir(), next, BundleOptions{KeyFile: opts.KeyFile, OutputDir: sameDir}); err != nil {
		t.Fatalf("identical package: %v", err)
	}
	oldBytes, err := os.ReadFile(filepath.Join(prior, "dedicated.zip"))
	if err != nil {
		t.Fatal(err)
	}
	newBytes, err := os.ReadFile(filepath.Join(sameDir, "dedicated.zip"))
	if err != nil || !bytes.Equal(oldBytes, newBytes) {
		t.Fatal("same-version package archive was not reused")
	}
	mustWrite(t, filepath.Join(input, "Scripts", "main.lua"), []byte("return { changed = true }"))
	changed, cleanupChanged, err := LoadCreatorRecipe(filename, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupChanged()
	if _, err := Bundle(context.Background(), changed.RecipeInputDir(), changed, BundleOptions{KeyFile: opts.KeyFile, OutputDir: filepath.Join(t.TempDir(), "changed")}); err == nil || !strings.Contains(err.Error(), "bump [mod].version") {
		t.Fatalf("changed same-version package: %v", err)
	}
}
