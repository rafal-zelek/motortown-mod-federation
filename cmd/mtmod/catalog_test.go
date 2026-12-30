package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/catalog"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
)

func mtmod(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(context.Background(), args, &out, io.Discard)
	return out.String(), err
}

func must(t *testing.T, args ...string) string {
	t.Helper()
	out, err := mtmod(t, args...)
	if err != nil {
		t.Fatalf("mtmod %s: %v", strings.Join(args, " "), err)
	}
	return out
}

func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in:\n%s", part, text)
		}
	}
}

func catalogFile(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(catalog.FileName)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCatalogAssetIsTheReleaseAsset(t *testing.T) {
	if catalog.AssetName != github.EnvelopeName {
		t.Fatalf("catalog names %s, publish uploads %s", catalog.AssetName, github.EnvelopeName)
	}
}

// The fixture is a repository with two mods in one release.
func TestCatalogFixture(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/catalog-repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	must(t, "catalog", "--check", "--owner", "example-garage")
	must(t, "bundle", "build", "--commit", strings.Repeat("a", 40), "--vt", "off", "--output", filepath.Join(t.TempDir(), "release"))
	before := catalogFile(t)
	contains(t, must(t, "catalog"), catalog.FileName+" is unchanged")
	if catalogFile(t) != before {
		t.Fatal("rewrote a current catalog")
	}
	if _, err := mtmod(t, "catalog", "--check", "--owner", "someone-else"); err == nil || !strings.Contains(err.Error(), "repository owner") {
		t.Fatal(err)
	}
}

func TestCatalogOnline(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/catalog-repo")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	status := http.StatusNotFound
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		if status == http.StatusFound {
			// The storage host must not be asked.
			w.Header().Set("Location", "http://storage.invalid/file")
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	before := githubAddress
	defer func() { githubAddress = before }()
	githubAddress = server.URL
	online := func() (string, error) {
		return mtmod(t, "catalog", "--check", "--online", "--owner", "example-garage", "--tag", "v1.4.0-rc.1")
	}
	out, err := online()
	if err == nil || !strings.Contains(err.Error(), "/example-garage/motortown-mods/releases/download/v1.4.0/"+catalog.AssetName) {
		t.Fatalf("a missing release passed: %v", err)
	}
	contains(t, out, "Note: v1.4.0-rc.1")
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "HEAD ") {
		t.Fatalf("requests %v", asked)
	}
	status = http.StatusFound
	if out, err = online(); err != nil {
		t.Fatal(err)
	}
	contains(t, out, "All release files that it names are on GitHub")
	status = http.StatusTooManyRequests
	if _, err = online(); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("an unclear answer passed: %v", err)
	}
	if _, err := mtmod(t, "catalog", "--online"); err == nil {
		t.Fatal("--online without --check was accepted")
	}
}

func TestCatalogCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	recipe := func(version string) string {
		return "[mod]\nid = \"acme.dimmer\"\nname = \"Dimmer\"\nversion = \"" + version + "\"\ntarget = \"client\"\n" +
			"repository = \"acme/mods\"\n[compatibility]\nmod_loader = \"1.x\"\n[entrypoints]\nlua = \"Scripts/main.lua\"\n"
	}
	writeTree(t, ".", map[string]string{
		".git/HEAD":            strings.Repeat("a", 40) + "\n",
		".git/config":          "[remote \"origin\"]\n  url = git@github.com:acme/mods.git\n",
		"creator-release.toml": recipe("1.0.0"),
		"dimmer/mtmod.toml":    recipe("1.0.0"),
	})
	contains(t, must(t, "catalog", "--check"), "No "+catalog.FileName+", nothing to check")
	contains(t, must(t, "catalog", "--version", "1.0.0-rc.1"), "1.0.0-rc.1 is a pre-release")
	if _, err := os.Stat(catalog.FileName); !os.IsNotExist(err) {
		t.Fatal("a pre-release created the catalog")
	}

	contains(t, must(t, "catalog"), "added acme.dimmer 1.0.0", "Replace every TODO_FILL_")
	if _, err := mtmod(t, "catalog", "--check"); err == nil || !strings.Contains(err.Error(), "placeholders") {
		t.Fatal(err)
	}
	written := strings.NewReplacer("TODO_FILL_NAME", "Acme", "TODO_FILL_SUMMARY", "Dims.").Replace(catalogFile(t))
	// The owner of a link comes from the origin remote.
	written = strings.Replace(written, `"name": "Acme",`, "\"name\": \"Acme\",\n  \"homepage\": \"https://github.com/Acme/mods\",", 1)
	writeTree(t, ".", map[string]string{catalog.FileName: written})
	contains(t, must(t, "catalog", "--check"), "is valid and matches the recipe")
	contains(t, must(t, "catalog", "--check", "--tag", "v1.0.0-rc.3"), "matches", "Note: v1.0.0-rc.3 is a pre-release", "It points at v1.0.0:")
	if out := must(t, "catalog", "--check", "--tag", "v1.0.0"); strings.Contains(out, "Note") {
		t.Fatalf("a final tag gets a note: %s", out)
	}

	writeTree(t, ".", map[string]string{"creator-release.toml": recipe("1.1.0"), "dimmer/mtmod.toml": recipe("1.1.0")})
	for args, fix := range map[string]string{
		"":                         "  mtmod catalog",
		"--file dimmer/mtmod.toml": "  mtmod catalog --file dimmer/mtmod.toml",
		"--tag v2.0.0-rc.1":        "  mtmod catalog --tag v2.0.0",
		"--version 1.2.0-rc.1":     "  mtmod catalog --version 1.2.0",
	} {
		_, err := mtmod(t, append([]string{"catalog", "--check"}, strings.Fields(args)...)...)
		if err == nil || !strings.HasSuffix(err.Error(), fix) {
			t.Fatalf("%s: %v", args, err)
		}
	}
	for _, args := range [][]string{{"--tag", "v1.1.0-rc.1"}, {"--version", "1.1.0-rc.1"}} {
		contains(t, must(t, append([]string{"catalog"}, args...)...), "pre-release")
		if catalogFile(t) != written {
			t.Fatal("a pre-release changed the catalog")
		}
	}
	contains(t, must(t, "catalog"), "release 1.0.0 (v1.0.0) -> 1.1.0 (v1.1.0)", "Updated")
	must(t, "catalog", "--check")
	contains(t, catalogFile(t), `"summary": "Dims."`, `"previous": [`)

	// A product tag that differs from the recipe version.
	must(t, "catalog", "--tag", "v2.0.0")
	must(t, "catalog", "--check", "--tag", "v2.0.0-rc.1")
	for _, bad := range []string{"2.0.0", "dimmer-v2.0.0"} {
		if _, err := mtmod(t, "catalog", "--tag", bad); err == nil || !strings.Contains(err.Error(), "--tag must be v") {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}
