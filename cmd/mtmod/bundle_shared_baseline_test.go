package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

func TestBundleAutoUsesPackageVersionAcrossProductTags(t *testing.T) {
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
	ring := &signing.Keyring{Revision: 1, Keys: []signing.Key{{ID: signing.KeyID(public), PublicKey: public, Repository: "https://github.com/demo/mod", Status: signing.Active, IntroducedRevision: 1}}}
	data, err := json.Marshal(ring)
	if err != nil {
		t.Fatal(err)
	}
	write("ring.json", data)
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
`
	write("creator-release.toml", []byte(recipe))
	commit := strings.Repeat("a", 40)
	args := func(output string, extra ...string) []string {
		return append([]string{"dist", "--commit", commit, "--key-file", "key", "--keyring", "ring.json", "--output", output}, extra...)
	}
	noFetch := func(context.Context, string, string, string, string) (string, error) {
		t.Fatal("unexpected fetch")
		return "", nil
	}
	if err := bundleWithBaseline(t.Context(), args("prior", "--tag", "v9.0.0"), io.Discard, io.Discard, noFetch); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir("prior")
	if err != nil {
		t.Fatal(err)
	}
	type asset struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	var assets []asset
	fileData := map[int64][]byte{}
	for i, f := range files {
		id := int64(i + 1)
		assets = append(assets, asset{id, f.Name()})
		fileData[id], err = os.ReadFile(filepath.Join("prior", f.Name()))
		if err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/repos/demo/mod")
		switch {
		case path == "/releases":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"tag_name": "v999.0.0", "assets": []any{}}, map[string]any{"tag_name": "v9.0.0", "assets": assets}})
		case strings.HasPrefix(path, "/commits/refs/tags/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": commit})
		case strings.HasPrefix(path, "/releases/assets/"):
			id, _ := strconv.ParseInt(strings.TrimPrefix(path, "/releases/assets/"), 10, 64)
			if value, ok := fileData[id]; ok {
				_, _ = w.Write(value)
			} else {
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	calls := 0
	fetch := func(ctx context.Context, filename, version, keyringPath, output string) (string, error) {
		calls++
		h, err := release.LoadRecipeHistory(filename, version, keyringPath)
		if err != nil {
			return "", err
		}
		if h.PackageID != "demo.mod" || h.PackagePath != "dedicated" {
			return "", fmt.Errorf("invalid package history: %+v", h)
		}
		c := github.Client{APIBaseURL: server.URL, Keyring: h.Keyring}
		return c.FetchPackageBaseline(ctx, h.Repository, h.Version, h.PackageID, h.PackagePath, output)
	}
	write("creator-release.toml", []byte(strings.Replace(recipe, `version = "1.0.0"`, `version = "1.1.0"`, 1)))
	for _, tc := range []struct{ name, tag, version string }{{"stable", "v10.0.0", "1.1.0"}, {"rc", "v10.0.0-rc.1", "1.1.0-rc.1"}} {
		t.Run(tc.name, func(t *testing.T) {
			if err := bundleWithBaseline(t.Context(), args(tc.name, "--tag", tc.tag, "--previous-release", "auto"), io.Discard, io.Discard, fetch); err != nil {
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
