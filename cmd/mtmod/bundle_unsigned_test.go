package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestBundleWithoutKeyRequiresUnsigned(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MTMOD_TRUSTED_KEYRING", "")
	t.Setenv("MTMOD_SIGNING_KEY_FILE", "")
	t.Setenv("MTMOD_SIGNING_KEY_PEM", "")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir("dist", 0700); err != nil {
		t.Fatal(err)
	}
	write("dist/main.lua", "return {}")
	recipe := `[mod]
id = "demo.mod"
name = "Demo"
target = "dedicated"
version = "1.0.0"
repository = "demo/mod"
[entrypoints]
lua = "main.lua"
`
	write("creator-release.toml", recipe)
	bundle := func(out io.Writer, extra ...string) error {
		args := append([]string{"dist", "--commit", strings.Repeat("a", 40), "--output", "out"}, extra...)
		return bundleCommand(t.Context(), args, out, io.Discard)
	}
	err := bundle(io.Discard)
	for _, want := range []string{"MTMOD_SIGNING_KEY_FILE", "MTMOD_SIGNING_KEY_PEM", "--unsigned"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected missing key error naming %s, got %v", want, err)
		}
	}
	assertBundlePathMissing(t, "out")
	if err := bundle(io.Discard, "--unsigned", "--key-file", "key"); err == nil {
		t.Fatal("accepted --unsigned with --key-file")
	}
	var stdout bytes.Buffer
	if err := bundle(&stdout, "--unsigned"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "sign_status=skipped_by_flag") {
		t.Fatalf("unexpected output: %s", &stdout)
	}
}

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
