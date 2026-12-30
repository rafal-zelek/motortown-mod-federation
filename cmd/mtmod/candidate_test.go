package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func TestBundleFromCandidateThroughFakeGitHub(t *testing.T) {
	t.Run("loose objects", func(t *testing.T) { testBundleFromCandidate(t, false, false) })
	t.Run("packed objects", func(t *testing.T) { testBundleFromCandidate(t, true, false) })
	t.Run("several mods", func(t *testing.T) { testBundleFromCandidate(t, false, true) })
}

// With list, the recipe has two mods that are released together, each in its own
// folder of the build input.
func testBundleFromCandidate(t *testing.T, packed, list bool) {
	work := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", args...)
		command.Dir = work
		body, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, body)
		}
		return strings.TrimSpace(string(body))
	}
	git("init", "-q")
	git("remote", "add", "origin", "https://github.com/acme/game-mod")
	recipe := filepath.Join(work, "creator-release.toml")
	content := `[mod]
id = "acme.test"
name = "Test"
repository = "https://github.com/acme/game-mod"
target = "dedicated"
version = "1.0.0"
[entrypoints]
lua = "Scripts/main.lua"
[compatibility]
mod_loader = "1.x"
`
	folders := []string{""}
	if list {
		folders = []string{"acme.other", "acme.test"}
		content = `version = "1.0.0"
repository = "acme/game-mod"
`
		for _, id := range folders {
			content += "[[mods]]\nid = \"" + id + "\"\nname = \"Test\"\n[mods.entrypoints]\nlua = \"Scripts/main.lua\"\n[mods.compatibility]\nmod_loader = \"1.x\"\n"
		}
	}
	if err := os.WriteFile(recipe, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "source")
	commit := git("rev-parse", "HEAD")
	if packed {
		git("gc", "-q")
		if loose := git("count-objects"); !strings.HasPrefix(loose, "0 objects") {
			t.Fatalf("fixture still has loose objects: %s", loose)
		}
	}
	// Promotion must work in the distroless image, which has no git.
	t.Setenv("PATH", t.TempDir())
	input := filepath.Join(work, "input")
	rcExecutables := map[string]bool{}
	for _, folder := range folders {
		root := filepath.Join(input, folder)
		if err := os.MkdirAll(filepath.Join(root, "Scripts"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "Scripts/main.lua"), []byte("print('test')\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "launcher.sh"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "tool"), []byte("\x7fELF\x02\x01"), 0644); err != nil {
			t.Fatal(err)
		}
		rcExecutables[path.Join(folder, "tool")] = true
	}
	rc := filepath.Join(work, "rc")
	rcOpts := release.RecipeOptions{Version: "1.0.0", Tag: "v2.0.0-rc.1", Commit: commit, OutputDir: rc,
		InputExecutables: rcExecutables}
	if err := resolveBundleChannel(recipe, &rcOpts); err != nil {
		t.Fatal(err)
	}
	spec, cleanup, err := release.LoadCreatorRecipe(recipe, input, rcOpts)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if _, err := release.Bundle(t.Context(), spec.RecipeInputDir(), spec, release.BundleOptions{OutputDir: rc}); err != nil {
		t.Fatal(err)
	}
	sigstore := attesttest.New(t, "sigstore")
	sigstore.AttestRelease(rc)
	var envelope []byte
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/repos/acme/game-mod") {
		case "/releases": // publish reads the published history; this is the first release
			_, _ = w.Write([]byte("[]"))
		case "/releases/tags/v2.0.0-rc.1":
			assets := []map[string]any{}
			if envelope != nil {
				assets = append(assets, map[string]any{"id": 11, "name": github.EnvelopeName})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "tag_name": "v2.0.0-rc.1", "prerelease": true, "upload_url": server.URL + "/repos/acme/game-mod/releases/7/assets{?name,label}", "assets": assets})
		case "/commits/refs/tags/v2.0.0-rc.1":
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": commit})
		case "/releases/7/assets":
			if r.Method != http.MethodPost {
				t.Errorf("wrong method: %s", r.Method)
				w.WriteHeader(400)
				return
			}
			envelope, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
		case "/releases/7": // the VirusTotal line in the notes
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "tag_name": "v2.0.0-rc.1"})
		case "/releases/assets/11":
			_, _ = w.Write(envelope)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("GH_TOKEN", "fixture-token")
	client := &github.Client{APIBaseURL: server.URL, Trust: attest.NewVerifier(attest.Roots{Override: sigstore.Root()})}
	if _, err := client.Publish(t.Context(), rc); err != nil {
		t.Fatal(err)
	}
	if err := bundleCommand(t.Context(), []string{"--file", recipe, "--tag", "v2.0.0", "--from-candidate", "v2.0.0-rc.1"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "requires --output") {
		t.Fatalf("allowed temporary promoted output: %v", err)
	}
	stableOpts := release.RecipeOptions{Version: "1.0.0", Tag: "v2.0.0", Commit: commit}
	if err := resolveBundleChannel(recipe, &stableOpts); err != nil {
		t.Fatal(err)
	}
	selected, done, err := fetchCandidateInput(t.Context(), recipe, "v2.0.0-rc.1", &stableOpts, client)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	for _, folder := range folders {
		for name, want := range map[string]string{"Scripts/main.lua": "print('test')\n", "launcher.sh": "#!/bin/sh\n"} {
			data, err := os.ReadFile(filepath.Join(selected, folder, name))
			if err != nil || string(data) != want {
				t.Fatalf("selected %s/%s: %q, %v", folder, name, data, err)
			}
		}
	}
	stable, finish, err := release.LoadCreatorRecipe(recipe, selected, stableOpts)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	output := filepath.Join(work, "stable")
	if _, err := release.Bundle(t.Context(), stable.RecipeInputDir(), stable, release.BundleOptions{OutputDir: output}); err != nil {
		t.Fatal(err)
	}
	verified, err := release.Verify(filepath.Join(output, release.RootName))
	if err != nil {
		t.Fatal(err)
	}
	if verified.Root.Tag != "v2.0.0" || len(verified.Packages) != len(folders) {
		t.Fatalf("wrong promoted identity: %+v", verified.Root)
	}
	for i, artifact := range verified.Root.Artifacts {
		if verified.Packages[i].Version != "1.0.0" {
			t.Fatalf("wrong promoted version: %+v", artifact)
		}
		promoted, err := zip.OpenReader(filepath.Join(output, artifact.Asset))
		if err != nil {
			t.Fatal(err)
		}
		defer promoted.Close()
		for name, want := range map[string]fs.FileMode{"payload/tool": 0755, "payload/Scripts/main.lua": 0644} {
			info, err := fs.Stat(promoted, name)
			if err != nil || info.Mode() != want {
				t.Fatalf("promoted %s mode: %v, %v; want %o", name, info, err, want)
			}
		}
	}
	// A CRLF checkout of the committed recipe is not a source change.
	if err := os.WriteFile(recipe, []byte(strings.ReplaceAll(content, "\n", "\r\n")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := release.RequireCommittedRecipe(recipe); err != nil {
		t.Fatalf("rejected CRLF checkout: %v", err)
	}
	if err := os.WriteFile(recipe, append([]byte(content), []byte("\n# uncommitted change\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fetchCandidateInput(t.Context(), recipe, "v2.0.0-rc.1", &stableOpts, client); err == nil || !strings.Contains(err.Error(), "differs from the checked-out source commit") {
		t.Fatalf("accepted changed source recipe: %v", err)
	}
}
