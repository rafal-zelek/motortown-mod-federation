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
[bundle]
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

// envelope attests a bundled release directory and packs it for GitHub.
func (f *fixture) envelope(directory string) []byte {
	f.t.Helper()
	f.sigstore.AttestRelease(directory)
	files := map[string][]byte{}
	entries, err := os.ReadDir(directory)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, entry := range entries {
		if files[entry.Name()], err = os.ReadFile(filepath.Join(directory, entry.Name())); err != nil {
			f.t.Fatal(err)
		}
	}
	return zipped(f.t, files)
}

func TestFetchBaselineAsVerifiedBundleInput(t *testing.T) {
	f := newFixture(t)
	f.commit = strings.Repeat("a", 40)
	f.releases["mods-v1.9.4"] = release{Tag: "mods-v1.9.4"}
	f.releases["mods-v1.11.0"] = release{Tag: "mods-v1.11.0"} // exact candidate retry
	f.releases["mods-v5.0.0"] = release{Tag: "mods-v5.0.0", Draft: true}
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
	recipe := write("creator-release.toml", []byte(baselineRecipe))
	opts := fedrelease.RecipeOptions{Commit: f.commit}
	spec, cleanup, err := fedrelease.LoadCreatorRecipe(recipe, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	published := filepath.Join(work, "published")
	if _, err := fedrelease.Bundle(t.Context(), spec.RecipeInputDir(), spec, fedrelease.BundleOptions{OutputDir: published}); err != nil {
		t.Fatal(err)
	}
	r := release{Tag: spec.Release.Tag}
	r.Assets = []asset{{ID: 1, Name: EnvelopeName}}
	f.files[1] = f.envelope(published)
	f.releases[r.Tag] = r
	c := f.client()
	dest := filepath.Join(work, "previous")
	history, err := fedrelease.LoadRecipeHistory(recipe, "1.11.0")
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
	envelope := f.files[1]
	for _, name := range []string{"core.zip", "sbom.spdx.json", fedrelease.AttestationName} {
		f.change(r.Tag, name, flip)
		expectFailure("baseline")
		f.files[1] = envelope
	}
	// An application release in the same repository says nothing about the mods.
	f.releases["mods-v9.0.0"] = release{Tag: "mods-v9.0.0", Assets: []asset{{ID: 9, Name: "app.zip"}}}
	if tag, err := fetch(); err != nil || tag != r.Tag {
		t.Fatalf("beside an application release = %q, %v", tag, err)
	}
	if err := os.RemoveAll(dest); err != nil {
		t.Fatal(err)
	}
	f.releases["mods-v9.0.0"] = release{Tag: "mods-v9.0.0", Assets: []asset{{ID: 9, Name: EnvelopeName}}}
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
				_ = json.NewEncoder(w).Encode([]release{{Tag: "v2.0.0", Assets: []asset{{ID: 1, Name: EnvelopeName}}}})
			}))
			defer server.Close()
			c := Client{Trust: f.trust(), APIBaseURL: server.URL}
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
					releases = append(releases, release{Tag: tag, Assets: []asset{{ID: 1, Name: EnvelopeName}}})
				}
				_ = json.NewEncoder(w).Encode(releases)
			}))
			defer server.Close()
			c := Client{APIBaseURL: server.URL, Trust: newFixture(t).trust()}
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

func TestPackageBaselineUsesPackageVersion(t *testing.T) {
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
	recipe := write("creator-release.toml", []byte(baselineRecipe))
	opts := fedrelease.RecipeOptions{Commit: f.commit, Tag: "v9.0.0", ProductVersion: "9.0.0"}
	spec, done, err := fedrelease.LoadCreatorRecipe(recipe, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	published := filepath.Join(work, "published")
	if _, err := fedrelease.Bundle(t.Context(), spec.RecipeInputDir(), spec, fedrelease.BundleOptions{OutputDir: published}); err != nil {
		t.Fatal(err)
	}
	r := release{Tag: "v9.0.0"}
	r.Assets = []asset{{ID: 1, Name: EnvelopeName}}
	f.files[1] = f.envelope(published)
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
