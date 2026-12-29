package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

func TestBundlePreviousReleaseAuto(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MTMOD_TRUSTED_KEYRING", "")
	t.Setenv("MTMOD_SIGNING_KEY_FILE", "")
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	write("key", private.Seed())
	ring, err := json.Marshal(signing.Keyring{Revision: 1, Keys: []signing.Key{{
		ID: signing.KeyID(public), PublicKey: public, Repository: "https://github.com/demo/mod",
		Status: signing.Active, IntroducedRevision: 1,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	write("ring.json", ring)
	if err := os.Mkdir("dist", 0755); err != nil {
		t.Fatal(err)
	}
	write("dist/file.txt", []byte("payload"))
	if err := run(context.Background(), []string{
		"release", "init", "--package-id", "demo.mod", "--repository", "demo/mod", "--target", "Mods/Demo",
	}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	args := func(output string, extra ...string) []string {
		return append([]string{"dist", "--commit", strings.Repeat("a", 40), "--key-file", "key",
			"--keyring", "ring.json", "--output", output}, extra...)
	}
	var temp string
	first := func(gotCtx context.Context, filename, version, keyringPath, output string) (string, error) {
		if gotCtx != ctx || filename != "creator-release.toml" || version != "0.1.0" || keyringPath != "ring.json" {
			t.Fatalf("unexpected discovery inputs: %v %q %q %q", gotCtx, filename, version, keyringPath)
		}
		temp = filepath.Dir(output)
		assertBundlePathMissing(t, output)
		return "", nil
	}
	if err := bundleWithBaseline(ctx, args("auto", "--version", "0.1.0", "--previous-release", "auto"), io.Discard, io.Discard, first); err != nil {
		t.Fatal(err)
	}
	if temp == "" {
		t.Fatal("auto did not call discovery")
	}
	assertBundlePathMissing(t, temp)
	if _, err := release.Inspect("auto"); err != nil {
		t.Fatalf("first release bundle: %v", err)
	}

	noFetch := func(context.Context, string, string, string, string) (string, error) {
		t.Fatal("unexpected baseline discovery for local bundle")
		return "", nil
	}
	if err := bundleWithBaseline(ctx, args("offline"), io.Discard, io.Discard, noFetch); err != nil {
		t.Fatal(err)
	}
	if err := bundleWithBaseline(ctx, args("explicit", "--previous-release", "./auto"), io.Discard, io.Discard, noFetch); err != nil {
		t.Fatal(err)
	}

	recipe, err := os.ReadFile("creator-release.toml")
	if err != nil {
		t.Fatal(err)
	}
	write("creator-release.toml", append(recipe, []byte(`
[defaults.engine]
game = "MotorTown"
loader = "ue4ss"
`)...))

	previous := func(_ context.Context, _, _, _, output string) (string, error) {
		temp = filepath.Dir(output)
		if err := os.CopyFS(output, os.DirFS("auto")); err != nil {
			return "", err
		}
		return "v0.1.0", nil
	}
	if err := bundleWithBaseline(ctx, args("insufficient", "--previous-release", "auto"), io.Discard, io.Discard, previous); err == nil || !strings.Contains(err.Error(), "requires version 0.2.0") {
		t.Fatalf("expected the signed baseline to enforce a compatibility bump: %v", err)
	}
	assertBundlePathMissing(t, "insufficient")
	assertBundlePathMissing(t, temp)
	if err := bundleWithBaseline(ctx, args("next", "--version", "0.2.0", "--previous-release", "auto"), io.Discard, io.Discard, previous); err != nil {
		t.Fatal(err)
	}
	if root, err := release.Inspect("next"); err != nil || root.Release != "0.2.0" {
		t.Fatalf("next release bundle: %+v, %v", root, err)
	}
	assertBundlePathMissing(t, temp)

	apiErr := errors.New("fixture release API error")
	broken := func(_ context.Context, _, _, _, output string) (string, error) {
		temp = filepath.Dir(output)
		return "", apiErr
	}
	if err := bundleWithBaseline(ctx, args("unavailable", "--previous-release", "auto"), io.Discard, io.Discard, broken); !errors.Is(err, apiErr) {
		t.Fatalf("expected API error, got %v", err)
	}
	assertBundlePathMissing(t, "unavailable")
	assertBundlePathMissing(t, temp)
}

func assertBundlePathMissing(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %q to be absent, got %v", name, err)
	}
}
