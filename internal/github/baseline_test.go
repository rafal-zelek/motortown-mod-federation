package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

const baselineRecipe = `schema = "motortown/creator/v1"
[release]
repository = "acme/game-mod"
version = "1.10.0"
tag_prefix = "mods-v"
[signing]
keyring = "trusted.json"
[bundle]
sign = "required"
vt = "off"
[[packages]]
path = "core"
[packages.manifest]
id = "test.core"
[[packages.manifest.managed_paths]]
source = "payload"
target = "Mods/Core"
strategy = "directory"
[[packages.files]]
input = "."
source = "."
target = "payload"
`

func TestFetchBaselineAsVerifiedBundleInput(t *testing.T) {
	f := newFixture(t)
	f.commit = strings.Repeat("a", 40)
	f.releases["mods-v1.9.4"] = release{Tag: "mods-v1.9.4"}
	f.releases["mods-v1.11.0"] = release{Tag: "mods-v1.11.0"} // exact candidate retry
	f.releases["mods-v5.0.0"] = release{Tag: "mods-v5.0.0", Draft: true}
	f.releases["mods-v4.0.0"] = release{Tag: "mods-v4.0.0", Prerelease: true}
	f.releases["mods-v4.0.0-rc.2"] = release{Tag: "mods-v4.0.0-rc.2"}
	f.releases["v7.0.0"] = release{Tag: "v7.0.0"}
	work := t.TempDir()
	input := filepath.Join(work, "dist")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(work, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("dist/file.txt", []byte("example mod"))
	ring, err := json.Marshal(f.keyring)
	if err != nil {
		t.Fatal(err)
	}
	write("trusted.json", ring)
	recipe := write("creator-release.toml", []byte(baselineRecipe))
	opts := fedrelease.RecipeOptions{Commit: f.commit, KeyFile: write("seed", f.private.Seed())}
	spec, cleanup, err := fedrelease.LoadCreatorRecipe(recipe, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	published := filepath.Join(work, "published")
	if _, err := fedrelease.Bundle(t.Context(), spec.RecipeInputDir(), spec, fedrelease.BundleOptions{OutputDir: published, KeyFile: opts.KeyFile}); err != nil {
		t.Fatal(err)
	}
	r := release{Tag: spec.Release.Tag}
	files, err := os.ReadDir(published)
	if err != nil {
		t.Fatal(err)
	}
	for i, file := range files {
		id := int64(i + 1)
		r.Assets = append(r.Assets, asset{id, file.Name()})
		f.files[id], err = os.ReadFile(filepath.Join(published, file.Name()))
		if err != nil {
			t.Fatal(err)
		}
	}
	f.releases[r.Tag] = r
	c := f.client()
	dest := filepath.Join(work, "previous")
	history, err := fedrelease.LoadRecipeHistory(recipe, "1.11.0", "")
	if err != nil {
		t.Fatal(err)
	}
	fetch := func() (string, error) {
		return c.FetchBaseline(t.Context(), history.Repository, history.TagPrefix, history.Version, dest)
	}
	tag, err := fetch()
	if tag != r.Tag || err != nil {
		t.Fatalf("fetch = %q, %v", tag, err)
	}
	opts.Version, opts.PreviousRelease = history.Version, dest
	_, done, err := fedrelease.LoadCreatorRecipe(recipe, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	done()
	if _, err := fetch(); err == nil {
		t.Fatal("allowed existing destination")
	}
	if err := os.RemoveAll(dest); err != nil {
		t.Fatal(err)
	}
	expectFailure := func(part string) {
		t.Helper()
		if _, err := fetch(); err == nil || !strings.Contains(err.Error(), part) {
			t.Fatalf("expected %q, got %v", part, err)
		}
		if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial output after failure: %v", err)
		}
	}
	f.commit = strings.Repeat("b", 40)
	expectFailure("commit")
	f.commit = opts.Commit
	for _, name := range []string{"core.zip", "sbom.spdx.json", signatureAsset} {
		a, err := r.asset(name)
		if err != nil {
			t.Fatal(err)
		}
		f.files[a.ID][0] ^= 1
		expectFailure("baseline")
		f.files[a.ID][0] ^= 1
	}
	f.releases["mods-v9.0.0"] = release{Tag: "mods-v9.0.0"}
	expectFailure("predates")
	delete(f.releases, "mods-v9.0.0")
	delete(f.releases, r.Tag)
	if tag, err := fetch(); err != nil || tag != "" {
		t.Fatalf("missing federation release = %q, %v", tag, err)
	}
	delete(f.releases, "mods-v1.9.4")
	if tag, err := fetch(); err != nil || tag != "" {
		t.Fatalf("first release = %q, %v", tag, err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected first release output: %v", err)
	}
}

func TestFetchBaselineReadsWholeHistory(t *testing.T) {
	f := newFixture(t)
	for _, test := range []struct {
		status   int
		contains string
	}{
		{http.StatusOK, "predates"},
		{http.StatusForbidden, "403"},
		{http.StatusNotFound, "history"},
	} {
		t.Run(fmt.Sprint(test.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("page") == "1" {
					page := make([]release, 100)
					for i := range page {
						page[i] = release{Tag: fmt.Sprintf("unrelated-%d", i)}
					}
					_ = json.NewEncoder(w).Encode(page)
					return
				}
				w.WriteHeader(test.status)
				_ = json.NewEncoder(w).Encode([]release{{Tag: "v2.0.0"}})
			}))
			defer server.Close()
			c := Client{Keyring: f.keyring, APIBaseURL: server.URL}
			_, err := c.FetchBaseline(t.Context(), fixtureRepository, "v", "1.0.0", filepath.Join(t.TempDir(), "output"))
			if err == nil || !strings.Contains(err.Error(), test.contains) {
				t.Fatalf("expected %q, got %v", test.contains, err)
			}
		})
	}
}

func TestPreviousReleaseForPrerelease(t *testing.T) {
	for _, tc := range []struct {
		candidate string
		tags      []string
		want      string
		fail      bool
	}{
		{"2.0.0-rc.1", []string{"v1.9.0", "v1.10.0", "v2.0.0-rc.1"}, "v1.10.0", false},
		{"2.0.0-snapshot.1", []string{"v1.9.0", "v2.0.0"}, "", true},
		{"2.0.0-rc.1", []string{"v2.1.0"}, "", true},
		{"2.0.0", []string{"v1.9.0", "v2.0.0"}, "v1.9.0", false},
	} {
		t.Run(tc.candidate+fmt.Sprint(tc.tags), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				releases := make([]release, 0, len(tc.tags))
				for _, tag := range tc.tags {
					releases = append(releases, release{Tag: tag, Assets: []asset{{ID: 1, Name: signatureAsset}}})
				}
				_ = json.NewEncoder(w).Encode(releases)
			}))
			defer server.Close()
			c := Client{APIBaseURL: server.URL, Keyring: newFixture(t).keyring}
			s, _, err := c.sourceSession(resolver.SourceSelector{RepositoryURL: fixtureRepository, Selector: tc.candidate})
			if err != nil {
				t.Fatal(err)
			}
			v, err := semver.StrictNewVersion(tc.candidate)
			if err != nil {
				t.Fatal(err)
			}
			previous, err := s.previousReleases(t.Context(), "v", v)
			var got release
			if len(previous) > 0 {
				got = previous[0]
			}
			if (err != nil) != tc.fail || got.Tag != tc.want {
				t.Fatalf("got %q, %v; want %q, fail %v", got.Tag, err, tc.want, tc.fail)
			}
		})
	}
}

func TestPackageBaselineUsesSignedPackageVersion(t *testing.T) {
	f := newFixture(t)
	f.commit = strings.Repeat("a", 40)
	work := t.TempDir()
	input := filepath.Join(work, "dist")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(work, name)
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("dist/file.txt", []byte("example mod"))
	ring, err := json.Marshal(f.keyring)
	if err != nil {
		t.Fatal(err)
	}
	write("trusted.json", ring)
	recipe := write("creator-release.toml", []byte(baselineRecipe))
	opts := fedrelease.RecipeOptions{Commit: f.commit, KeyFile: write("seed", f.private.Seed()), Tag: "v9.0.0", ProductVersion: "9.0.0"}
	spec, done, err := fedrelease.LoadCreatorRecipe(recipe, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	published := filepath.Join(work, "published")
	if _, err := fedrelease.Bundle(t.Context(), spec.RecipeInputDir(), spec, fedrelease.BundleOptions{OutputDir: published, KeyFile: opts.KeyFile}); err != nil {
		t.Fatal(err)
	}
	r := release{Tag: "v9.0.0"}
	files, err := os.ReadDir(published)
	if err != nil {
		t.Fatal(err)
	}
	for i, file := range files {
		id := int64(i + 1)
		r.Assets = append(r.Assets, asset{id, file.Name()})
		f.files[id], err = os.ReadFile(filepath.Join(published, file.Name()))
		if err != nil {
			t.Fatal(err)
		}
	}
	f.releases[r.Tag] = r
	c := f.client()
	dest := filepath.Join(work, "prior")
	tag, err := c.FetchPackageBaseline(t.Context(), fixtureRepository, "1.11.0-rc.1", "test.core", "core", dest)
	if err != nil || tag != "v9.0.0" {
		t.Fatalf("got %q, %v", tag, err)
	}
	// An RC of the published version may only reuse that package, so discovery
	// returns it and the bundle compares the content. Other channels cannot.
	if tag, err := c.FetchPackageBaseline(t.Context(), fixtureRepository, "1.10.0-rc.1", "test.core", "core", filepath.Join(work, "reuse")); err != nil || tag != "v9.0.0" {
		t.Fatalf("reusable stable package = %q, %v", tag, err)
	}
	for _, version := range []string{"1.9.0-rc.1", "1.10.0-snapshot.1"} {
		if _, err := c.FetchPackageBaseline(t.Context(), fixtureRepository, version, "test.core", "core", filepath.Join(work, "blocked")); err == nil || !strings.Contains(err.Error(), "predates published stable package") {
			t.Fatalf("%s after stable package: %v", version, err)
		}
	}
}
