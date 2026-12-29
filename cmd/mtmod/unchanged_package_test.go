package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
	"github.com/rafal-zelek/motortown-mod-federation/runtime"
)

const unchangedRecipe = `[mod]
id = "demo.mod"
name = "Demo"
target = "dedicated"
version = "1.0.0"
repository = "demo/mod"
[entrypoints]
lua = "main.lua"
`

// modRepository is a mod checkout in the working directory with a fake GitHub
// repository that keeps what gets published.
type modRepository struct {
	t       *testing.T
	client  *github.Client
	server  *httptest.Server
	tags    []string
	commits map[string]string
	files   map[string][]byte
	keyring *signing.Keyring
}

func newModRepository(t *testing.T) *modRepository {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, name := range []string{"MTMOD_TRUSTED_KEYRING", "MTMOD_SIGNING_KEY_FILE", "MTMOD_SIGNING_KEY_PEM"} {
		t.Setenv(name, "")
	}
	t.Setenv("GH_TOKEN", "fixture-token")
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "fixture-token")
	m := &modRepository{t: t, commits: map[string]string{}, files: map[string][]byte{}, keyring: &signing.Keyring{}}
	m.git("init", "-q")
	m.addKey("key")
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
	m.client = &github.Client{APIBaseURL: m.server.URL, Keyring: m.keyring}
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

// addKey trusts a new active key and stores its seed.
func (m *modRepository) addKey(name string) {
	m.t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		m.t.Fatal(err)
	}
	m.write(name, string(private.Seed()))
	m.keyring.Revision++
	m.keyring.Keys = append(m.keyring.Keys, signing.Key{ID: signing.KeyID(public), PublicKey: public,
		Repository: "https://github.com/demo/mod", Status: signing.Active, IntroducedRevision: m.keyring.Revision})
	m.saveKeyring()
}

func (m *modRepository) saveKeyring() {
	m.t.Helper()
	data, err := json.Marshal(m.keyring)
	if err != nil {
		m.t.Fatal(err)
	}
	m.write("keyring.json", string(data))
}

func (m *modRepository) fetch(ctx context.Context, filename, version, keyringPath, output string) (string, error) {
	h, err := release.LoadRecipeHistory(filename, version, keyringPath)
	if err != nil {
		return "", err
	}
	c := github.Client{APIBaseURL: m.server.URL, Keyring: h.Keyring}
	return c.FetchPackageBaseline(ctx, h.Repository, h.Version, h.PackageID, h.PackagePath, output)
}

func (m *modRepository) bundle(tag, key string) (string, error) {
	output := filepath.Join(m.t.TempDir(), "release")
	return output, bundleWithBaseline(m.t.Context(), []string{"dist", "--tag", tag, "--key-file", key,
		"--output", output, "--previous-release", "auto"}, io.Discard, io.Discard, m.fetch)
}

// promote builds the stable release from a published RC as --from-candidate does.
func (m *modRepository) promote(tag, candidate, previous string) string {
	m.t.Helper()
	output := filepath.Join(m.t.TempDir(), "release")
	opts := &release.RecipeOptions{Tag: tag, KeyFile: "key", OutputDir: output}
	if err := resolveBundleChannel("creator-release.toml", opts); err != nil {
		m.t.Fatal(err)
	}
	opts.PreviousRelease = previous
	input, cleanup, err := fetchCandidateInputWithClient(m.t.Context(), "creator-release.toml", candidate, opts, m.client)
	if err != nil {
		m.t.Fatal(err)
	}
	defer cleanup()
	if previous == "auto" {
		opts.PreviousRelease = filepath.Join(m.t.TempDir(), "baseline")
		if _, err := m.fetch(m.t.Context(), "creator-release.toml", opts.Version, "", opts.PreviousRelease); err != nil {
			m.t.Fatal(err)
		}
	}
	spec, done, err := release.LoadCreatorRecipe("creator-release.toml", input, *opts)
	if err != nil {
		m.t.Fatal(err)
	}
	defer done()
	if _, err := release.Bundle(m.t.Context(), spec.RecipeInputDir(), spec, release.BundleOptions{OutputDir: output, KeyFile: "key"}); err != nil {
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
	if _, err := m.client.Publish(m.t.Context(), directory); err != nil {
		m.t.Fatalf("publish %s: %v", tag, err)
	}
	return root.Artifacts[0].ArchiveSHA256
}

func (m *modRepository) release(tag, key, packageVersion string) string {
	m.t.Helper()
	directory, err := m.bundle(tag, key)
	if err != nil {
		m.t.Fatalf("bundle %s: %v", tag, err)
	}
	return m.publish(directory, tag, packageVersion)
}

func TestUnchangedPackageAcrossProductReleases(t *testing.T) {
	m := newModRepository(t)
	t.Setenv("SOURCE_DATE_EPOCH", "1000000000")
	first := m.release("v1.0.0", "key", "1.0.0")

	// The RC and its promotion carry the published bytes despite a new timestamp.
	t.Setenv("SOURCE_DATE_EPOCH", "1100000000")
	if got := m.release("v2.0.0-rc.1", "key", "1.0.0"); got != first {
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
	if _, err := m.bundle("v3.0.0-rc.1", "key"); err == nil || !strings.Contains(err.Error(), predates) {
		t.Fatalf("changed payload without a bump: %v", err)
	}
	m.write("dist/main.lua", "return {}")
	m.recipe(unchangedRecipe + "[compatibility]\nmod_loader = \">=1.0.0 <2.0.0\"\n")
	if _, err := m.bundle("v3.0.0-rc.1", "key"); err == nil || !strings.Contains(err.Error(), predates) {
		t.Fatalf("changed contract without a bump: %v", err)
	}

	m.write("dist/main.lua", "return {changed = true}")
	m.recipe(strings.Replace(unchangedRecipe, `version = "1.0.0"`, `version = "1.1.0"`, 1))
	m.release("v3.0.0-rc.1", "key", "1.1.0-rc.1")
	m.publish(m.promote("v3.0.0", "v3.0.0-rc.1", ""), "v3.0.0", "1.1.0")
}

func TestBundleAndPublishAcrossKeyRotation(t *testing.T) {
	m := newModRepository(t)
	first := m.release("v1.0.0", "key", "1.0.0")
	service := func() commands.Service {
		return commands.Service{Allow: []string{commands.NoScan}, Source: m.client, TrustRevision: m.keyring.Revision, RuntimeFiles: func(context.Context, string, string) (map[string][]byte, error) {
			return map[string][]byte{"MotorTown/Binaries/Win64/ue4ss/UE4SS.dll": []byte("runtime fixture")}, nil
		}}
	}
	server, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, lockPath := filepath.Join(server, "server.toml"), filepath.Join(server, "server.lock")
	if err := commands.Init(project); err != nil {
		t.Fatal(err)
	}
	source := resolver.SourceSelector{RepositoryURL: "https://github.com/demo/mod", Selector: "1.0.0"}
	if err := service().Add(t.Context(), project, source, commands.Overrides{}); err != nil {
		t.Fatal(err)
	}
	locked := func(tag string) {
		t.Helper()
		data, err := os.ReadFile(lockPath)
		if err != nil {
			t.Fatal(err)
		}
		lock, err := lockfile.Decode(data)
		if err != nil || len(lock.Packages) != 1 || lock.Packages[0].Release != tag || lock.Packages[0].SHA256 != first {
			t.Fatalf("lock, expected %s with %s: %+v, %v", tag, first, lock.Packages, err)
		}
	}
	m.addKey("next-key")
	// Reusing the package under the new key keeps it available after revocation.
	if got := m.release("v2.0.0", "next-key", "1.0.0"); got != first {
		t.Fatalf("rotation changed the package: %s, want %s", got, first)
	}
	m.keyring.Revision++
	m.keyring.Keys[0].Status = signing.Revoked
	m.saveKeyring()
	for _, selector := range []string{"1.0.0", resolver.Latest, resolver.LatestCompatible} {
		source.Selector = selector
		resolved, err := m.client.Resolve(t.Context(), source, manifest.Target{Game: "MotorTown", ModLoaderVersion: runtime.Version})
		if err != nil {
			t.Fatalf("%s after revocation: %v", selector, err)
		}
		if resolved.Root.Tag != "v2.0.0" || resolved.Artifact.ArchiveSHA256 != first {
			t.Fatalf("%s after revocation: %+v", selector, resolved.Root)
		}
		resolved.Close()
	}
	if err := service().Install(t.Context(), project, true); !errors.Is(err, signing.ErrRevokedKey) || !strings.Contains(err.Error(), "without --locked") {
		t.Fatalf("locked install of a revoked release: %v", err)
	}
	locked("v1.0.0")
	if err := service().Install(t.Context(), project, false); err != nil {
		t.Fatalf("install after revocation: %v", err)
	}
	locked("v2.0.0")
	if err := service().Install(t.Context(), project, true); err != nil {
		t.Fatalf("locked install after revocation: %v", err)
	}
	if _, err := m.bundle("v3.0.0", "key"); err == nil || !strings.Contains(err.Error(), "not a currently active key") {
		t.Fatalf("signed with a revoked key: %v", err)
	}
	if got := m.release("v3.0.0-rc.1", "next-key", "1.0.0"); got != first {
		t.Fatalf("revocation changed the package: %s, want %s", got, first)
	}
	m.recipe(strings.Replace(unchangedRecipe, `version = "1.0.0"`, `version = "0.9.0"`, 1))
	if _, err := m.bundle("v3.0.0", "next-key"); err == nil || !strings.Contains(err.Error(), "predates published stable package 1.0.0") {
		t.Fatalf("older package version: %v", err)
	}
	m.recipe(strings.Replace(unchangedRecipe, `version = "1.0.0"`, `version = "1.1.0"`, 1))
	m.release("v3.0.0", "next-key", "1.1.0")
}
