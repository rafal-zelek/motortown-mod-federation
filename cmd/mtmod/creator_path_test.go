package main

import (
	"bytes"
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

func TestCreatorFirstRelease(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("MTMOD_TRUSTED_KEYRING", "")
	t.Setenv("MTMOD_SIGNING_KEY_FILE", "")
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
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("signing.seed", private.Seed(), 0600); err != nil {
		t.Fatal(err)
	}
	ring := signing.Keyring{Revision: 1, Keys: []signing.Key{{
		ID: signing.KeyID(pub), PublicKey: pub, Repository: "https://github.com/demo/mod",
		Status: signing.Active, IntroducedRevision: 1,
	}}}
	data, err := json.Marshal(ring)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("keyring.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	snapshot := strings.Repeat("a", 40)
	if err := call("release", "validate", "--input", "dist", "--commit", snapshot); err != nil {
		t.Fatal(err)
	}
	if err := call("bundle", "dist", "--key-file", "signing.seed", "--keyring", "keyring.json", "--commit", snapshot); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join("dist", "release")
	if err := call("release", "verify", "--directory", out, "--keyring", "keyring.json"); err != nil {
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
		if bytes.Contains(b, []byte("signing.seed")) || bytes.Contains(b, []byte(work)) {
			t.Fatalf("private material reference in %s", asset)
		}
	}
}
