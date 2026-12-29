package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

func TestBundlePEMEnvironmentAndDefaultKeyring(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MTMOD_SIGNING_KEY_FILE", "")
	t.Setenv("MTMOD_TRUSTED_KEYRING", "")
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	t.Setenv("MTMOD_SIGNING_KEY_PEM", string(key))
	ring := &signing.Keyring{Revision: 1, Keys: []signing.Key{{ID: signing.KeyID(public), PublicKey: public, Repository: "https://github.com/demo/mod", Status: signing.Active, IntroducedRevision: 1}}}
	data, err := json.Marshal(ring)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(name, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("keyring.json", data)
	write("creator-release.toml", []byte(`[mod]
id = "demo.mod"
name = "Demo"
target = "dedicated"
version = "1.0.0"
repository = "demo/mod"
[entrypoints]
lua = "main.lua"
`))
	if err := os.Mkdir("dist", 0700); err != nil {
		t.Fatal(err)
	}
	write("dist/main.lua", []byte("return {}"))
	var stdout, stderr bytes.Buffer
	if err := bundleCommand(t.Context(), []string{"dist", "--commit", strings.Repeat("a", 40)}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stdout.Bytes(), key) || bytes.Contains(stderr.Bytes(), key) {
		t.Fatal("secret appeared in command output")
	}
	root := filepath.Join("dist", "release")
	verified, err := release.Verify(filepath.Join(root, release.RootName), ring)
	if err != nil {
		t.Fatal(err)
	}
	if verified.Root.Signature == nil {
		t.Fatal("bundle not signed")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		content, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(content, key) {
			t.Fatalf("secret found in %s", e.Name())
		}
		if strings.HasSuffix(e.Name(), ".zip") {
			zr, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range zr.File {
				r, err := f.Open()
				if err != nil {
					t.Fatal(err)
				}
				payload, err := io.ReadAll(r)
				r.Close()
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(payload, key) {
					t.Fatalf("secret found in ZIP %s", f.Name)
				}
			}
		}
	}
	t.Setenv("MTMOD_SIGNING_KEY_FILE", "some-key")
	if err := bundleCommand(t.Context(), []string{"dist", "--commit", strings.Repeat("a", 40), "--output", "another"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("expected conflicting key error: %v", err)
	}
}
