package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

const unchangedRecipe = `[mod]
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

// modRepository is a mod checkout in the working directory with a fake GitHub
// repository that keeps what gets published.
type modRepository struct {
	t        *testing.T
	client   *github.Client
	server   *httptest.Server
	tags     []string
	commits  map[string]string
	files    map[string][]byte
	sigstore *attesttest.Sigstore
}

func newModRepository(t *testing.T) *modRepository {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("GH_TOKEN", "fixture-token")
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "fixture-token")
	m := &modRepository{t: t, commits: map[string]string{}, files: map[string][]byte{}, sigstore: attesttest.New(t, "sigstore")}
	m.git("init", "-q")
	if err := os.Mkdir("dist", 0700); err != nil {
		t.Fatal(err)
	}
	m.write("dist/main.lua", "return {}")
	m.recipe(unchangedRecipe)
	const path = "/repos/demo/mod"
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		describe := func(i int) map[string]any {
			tag, id := m.tags[i], strconv.Itoa(i+1)
			assets := []map[string]any{}
			if m.files[id] != nil {
				assets = append(assets, map[string]any{"id": i + 1, "name": github.EnvelopeName})
			}
			return map[string]any{"id": i + 1, "tag_name": tag, "prerelease": strings.Contains(tag, "-rc."), "assets": assets,
				"upload_url": m.server.URL + path + "/releases/" + id + "/assets{?name,label}"}
		}
		if file, ok := strings.CutPrefix(r.URL.Path, "/demo/mod/releases/download/"); ok {
			for i, tag := range m.tags {
				if file == tag+"/"+github.EnvelopeName {
					_, _ = w.Write(m.files[strconv.Itoa(i+1)])
					return
				}
			}
		}
		route := strings.TrimPrefix(r.URL.Path, path)
		switch {
		case route == "/releases":
			list := []any{}
			for i := range m.tags {
				list = append(list, describe(i))
			}
			_ = json.NewEncoder(w).Encode(list)
		case strings.HasPrefix(route, "/releases/tags/"):
			for i, tag := range m.tags {
				if "/releases/tags/"+tag == route {
					_ = json.NewEncoder(w).Encode(describe(i))
					return
				}
			}
			http.NotFound(w, r)
		case strings.HasPrefix(route, "/releases/assets/"):
			_, _ = w.Write(m.files[strings.TrimPrefix(route, "/releases/assets/")])
		case r.Method == http.MethodPost && strings.HasSuffix(route, "/assets"):
			data, _ := io.ReadAll(r.Body)
			m.files[strings.TrimSuffix(strings.TrimPrefix(route, "/releases/"), "/assets")] = data
			w.WriteHeader(http.StatusCreated)
		case strings.HasPrefix(route, "/releases/"): // the VirusTotal line in the notes
			id, _ := strconv.Atoi(strings.TrimPrefix(route, "/releases/"))
			_ = json.NewEncoder(w).Encode(describe(id - 1))
		case strings.HasPrefix(route, "/commits/refs/tags/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": m.commits[strings.TrimPrefix(route, "/commits/refs/tags/")]})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(m.server.Close)
	m.client = &github.Client{APIBaseURL: m.server.URL, Trust: attest.NewVerifier(attest.Roots{Override: m.sigstore.Root()})}
	return m
}

func (m *modRepository) write(name, data string) {
	m.t.Helper()
	if err := os.WriteFile(name, []byte(data), 0600); err != nil {
		m.t.Fatal(err)
	}
}

func (m *modRepository) git(args ...string) string {
	m.t.Helper()
	body, err := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...).CombinedOutput()
	if err != nil {
		m.t.Fatalf("git %v: %v: %s", args, err, body)
	}
	return strings.TrimSpace(string(body))
}

// recipe commits a new creator recipe.
func (m *modRepository) recipe(content string) {
	m.t.Helper()
	m.write("creator-release.toml", content)
	m.git("add", "creator-release.toml")
	m.git("commit", "-qm", "recipe")
}

func (m *modRepository) fetch(ctx context.Context, filename, version, output string, _ *attest.Verifier) (string, error) {
	h, err := release.LoadRecipeHistory(filename, version)
	if err != nil {
		return "", err
	}
	return m.client.FetchPackageBaseline(ctx, h.Repository, h.Version, h.PackageID, h.PackagePath, output)
}

func (m *modRepository) bundle(tag string) (string, error) {
	output := filepath.Join(m.t.TempDir(), "release")
	return output, bundleWithBaseline(m.t.Context(), []string{"dist", "--tag", tag, "--output", output, "--previous-release", "auto"}, io.Discard, io.Discard, m.fetch)
}

// promote builds the stable release from a published RC as --from-candidate does.
func (m *modRepository) promote(tag, candidate, previous string) string {
	m.t.Helper()
	output := filepath.Join(m.t.TempDir(), "release")
	opts := &release.RecipeOptions{Tag: tag, OutputDir: output}
	if err := resolveBundleChannel("creator-release.toml", opts); err != nil {
		m.t.Fatal(err)
	}
	opts.PreviousRelease = previous
	input, cleanup, err := fetchCandidateInput(m.t.Context(), "creator-release.toml", candidate, opts, m.client)
	if err != nil {
		m.t.Fatal(err)
	}
	defer cleanup()
	if previous == "auto" {
		opts.PreviousRelease = filepath.Join(m.t.TempDir(), "baseline")
		if _, err := m.fetch(m.t.Context(), "creator-release.toml", opts.Version, opts.PreviousRelease, nil); err != nil {
			m.t.Fatal(err)
		}
	}
	spec, done, err := release.LoadCreatorRecipe("creator-release.toml", input, *opts)
	if err != nil {
		m.t.Fatal(err)
	}
	defer done()
	if _, err := release.Bundle(m.t.Context(), spec.RecipeInputDir(), spec, release.BundleOptions{OutputDir: output}); err != nil {
		m.t.Fatal(err)
	}
	return output
}

func (m *modRepository) publish(directory, tag, packageVersion string) string {
	m.t.Helper()
	root, err := release.Inspect(directory)
	if err != nil {
		m.t.Fatal(err)
	}
	if root.Tag != tag || root.Release != strings.TrimPrefix(tag, "v") || root.Artifacts[0].Version != packageVersion {
		m.t.Fatalf("release identity: %+v", root)
	}
	m.tags = append(m.tags, tag)
	m.commits[tag] = root.Commit
	m.sigstore.AttestRelease(directory)
	if _, err := m.client.Publish(m.t.Context(), directory); err != nil {
		m.t.Fatalf("publish %s: %v", tag, err)
	}
	return root.Artifacts[0].ArchiveSHA256
}

func (m *modRepository) release(tag, packageVersion string) string {
	m.t.Helper()
	directory, err := m.bundle(tag)
	if err != nil {
		m.t.Fatalf("bundle %s: %v", tag, err)
	}
	return m.publish(directory, tag, packageVersion)
}

func TestUnchangedPackageAcrossProductReleases(t *testing.T) {
	m := newModRepository(t)
	t.Setenv("SOURCE_DATE_EPOCH", "1000000000")
	first := m.release("v1.0.0", "1.0.0")

	// The RC and its promotion carry the published bytes despite a new timestamp.
	t.Setenv("SOURCE_DATE_EPOCH", "1100000000")
	if got := m.release("v2.0.0-rc.1", "1.0.0"); got != first {
		t.Fatalf("RC rebuilt the unchanged package: %s, want %s", got, first)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "1200000000")
	if root, err := release.Inspect(m.promote("v2.0.0", "v2.0.0-rc.1", "auto")); err != nil || root.Artifacts[0].ArchiveSHA256 != first {
		t.Fatalf("promotion with a discovered baseline: %+v, %v", root, err)
	}
	if got := m.publish(m.promote("v2.0.0", "v2.0.0-rc.1", ""), "v2.0.0", "1.0.0"); got != first {
		t.Fatalf("promotion rebuilt the unchanged package: %s, want %s", got, first)
	}

	const predates = "candidate package 1.0.0-rc.1 predates published stable package 1.0.0 in v1.0.0; bump [mod].version"
	m.write("dist/main.lua", "return {changed = true}")
	if _, err := m.bundle("v3.0.0-rc.1"); err == nil || !strings.Contains(err.Error(), predates) {
		t.Fatalf("changed payload without a bump: %v", err)
	}
	m.write("dist/main.lua", "return {}")
	m.recipe(strings.Replace(unchangedRecipe, `"1.x"`, `">=1.0.0 <3.0.0"`, 1))
	if _, err := m.bundle("v3.0.0-rc.1"); err == nil || !strings.Contains(err.Error(), predates) {
		t.Fatalf("changed contract without a bump: %v", err)
	}

	m.write("dist/main.lua", "return {changed = true}")
	m.recipe(strings.Replace(unchangedRecipe, `version = "1.0.0"`, `version = "1.1.0"`, 1))
	m.release("v3.0.0-rc.1", "1.1.0-rc.1")
	m.publish(m.promote("v3.0.0", "v3.0.0-rc.1", ""), "v3.0.0", "1.1.0")
}
