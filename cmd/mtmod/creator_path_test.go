package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func TestCreatorFirstRelease(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	call := func(args ...string) error { return run(context.Background(), args, io.Discard, io.Discard) }
	if err := os.Mkdir("dist", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("dist/readme.txt", []byte("payload"), 0644); err != nil {
		t.Fatal(err)
	}

	init := []string{"release", "init", "--package-id", "demo.mod", "--repository", "demo/mod", "--target", "Mods/Demo"}
	if err := call(init...); err != nil {
		t.Fatal(err)
	}
	if err := call(init...); !errors.Is(err, os.ErrExist) {
		t.Fatalf("init overwrote recipe: %v", err)
	}
	snapshot := strings.Repeat("a", 40)
	if err := call("release", "validate", "--input", "dist", "--commit", snapshot); err != nil {
		t.Fatal(err)
	}
	if err := call("bundle", "dist", "--commit", snapshot); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join("dist", "release")
	if err := call("release", "verify", "--directory", out); err != nil {
		t.Fatal(err)
	}
	root, err := release.Inspect(out)
	if err != nil {
		t.Fatal(err)
	}
	if root.Tag != "v0.1.0" || len(root.Artifacts) != 1 || root.Security == nil || root.Security.SBOM == nil || root.Security.Provenance == nil {
		t.Fatalf("release missing package or generated evidence: %+v", root)
	}
	for _, asset := range []string{"sbom.spdx.json", "provenance.json"} {
		b, err := os.ReadFile(filepath.Join(out, asset))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(work)) {
			t.Fatalf("local path in %s", asset)
		}
	}
}
