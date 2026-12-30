package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func TestBundleAutoUsesPackageVersionAcrossProductTags(t *testing.T) {
	t.Chdir(t.TempDir())
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir("dist", 0700); err != nil {
		t.Fatal(err)
	}
	write("dist/main.lua", []byte("return {}"))
	recipe := `[mod]
id = "demo.mod"
name = "Demo"
target = "dedicated"
version = "1.0.0"
repository = "demo/mod"
[entrypoints]
lua = "main.lua"
[compatibility]
mod_loader = "1.x"
`
	write("creator-release.toml", []byte(recipe))
	commit := strings.Repeat("a", 40)
	args := func(output string, extra ...string) []string {
		return append([]string{"dist", "--commit", commit, "--output", output}, extra...)
	}
	noFetch := func(context.Context, string, string, string, *attest.Verifier) (string, error) {
		t.Fatal("unexpected fetch")
		return "", nil
	}
	if err := bundleWithBaseline(t.Context(), args("prior", "--tag", "v9.0.0"), io.Discard, io.Discard, noFetch); err != nil {
		t.Fatal(err)
	}
	sigstore := attesttest.New(t, "sigstore")
	sigstore.AttestRelease("prior")
	var envelope bytes.Buffer
	archive := zip.NewWriter(&envelope)
	if err := archive.AddFS(os.DirFS("prior")); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	assets := []any{map[string]any{"id": 1, "name": github.EnvelopeName}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/repos/demo/mod")
		switch {
		case path == "/releases":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"tag_name": "v999.0.0", "assets": []any{}}, map[string]any{"tag_name": "v9.0.0", "assets": assets}})
		case strings.HasPrefix(path, "/commits/refs/tags/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": commit})
		case path == "/releases/assets/1":
			_, _ = w.Write(envelope.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	calls := 0
	fetch := func(ctx context.Context, filename, version, output string, trust *attest.Verifier) (string, error) {
		calls++
		h, err := release.LoadRecipeHistory(filename, version)
		if err != nil {
			return "", err
		}
		if h.PackageID != "demo.mod" || h.PackagePath != "dedicated" {
			return "", fmt.Errorf("invalid package history: %+v", h)
		}
		c := github.Client{APIBaseURL: server.URL, Trust: trust}
		return c.FetchPackageBaseline(ctx, h.Repository, h.Version, h.PackageID, h.PackagePath, output)
	}
	write("creator-release.toml", []byte(strings.Replace(recipe, `version = "1.0.0"`, `version = "1.1.0"`, 1)))
	for _, tc := range []struct{ name, tag, version string }{{"stable", "v10.0.0", "1.1.0"}, {"rc", "v10.0.0-rc.1", "1.1.0-rc.1"}} {
		t.Run(tc.name, func(t *testing.T) {
			if err := bundleWithBaseline(t.Context(), args(tc.name, "--tag", tc.tag, "--previous-release", "auto", "--trusted-root", sigstore.Root()), io.Discard, io.Discard, fetch); err != nil {
				t.Fatal(err)
			}
			root, err := release.Inspect(tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if root.Tag != tc.tag || root.Artifacts[0].Version != tc.version {
				t.Fatalf("root: %+v", root)
			}
		})
	}
	if calls != 2 {
		t.Fatalf("expected two baseline discoveries, got %d", calls)
	}
}
