package main

import (
	"io"
	"strings"
	"testing"
)

func TestReleaseInitRequiresLua(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, extra := range [][]string{nil, {"--native", "native/mod.dll"}} {
		args := append([]string{"--package-id", "demo.mod", "--repository", "demo/mod"}, extra...)
		if err := releaseInit(args, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "--lua") {
			t.Fatalf("expected --lua requirement, got %v", err)
		}
		assertBundlePathMissing(t, "creator-release.toml")
	}
}
