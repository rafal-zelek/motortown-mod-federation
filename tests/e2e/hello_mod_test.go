package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

// The example mod authors copy must bundle as documented, and install into a
// server that then starts it.
func TestHelloModExample(t *testing.T) {
	for _, name := range []string{"MOTORTOWN_GITHUB_TOKEN", "MOTORTOWN_VT_API_KEY", "MTMOD_TRUSTED_KEYRING", "MTMOD_SIGNING_KEY_FILE", "MTMOD_SIGNING_KEY_PEM"} {
		t.Setenv(name, "")
	}
	root, err := filepath.Abs("../..")
	must(t, err)
	mtmod := filepath.Join(t.TempDir(), "mtmod")
	if runtime.GOOS == "windows" {
		mtmod += ".exe"
	}
	run(t, root, "go", "build", "-o", mtmod, "./cmd/mtmod")
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS(filepath.Join(root, "examples/hello-mod"))))
	commit := strings.Repeat("a", 40)
	bundle := func(args ...string) string {
		return run(t, dir, mtmod, append([]string{"bundle", "./mod", "--commit", commit, "--vt", "off"}, args...)...)
	}
	if output := bundle("--unsigned", "--output", "dist"); !strings.Contains(output, "sign_status=skipped_by_flag") {
		t.Fatalf("unsigned bundle: %s", output)
	}

	// The loopback GitHub serves one repository, so publish the copy there.
	recipe := filepath.Join(dir, "creator-release.toml")
	text := string(read(t, recipe))
	own := strings.Replace(text, `repository = "you/hello-mod"`, `repository = "`+repo+`"`, 1)
	if own == text {
		t.Fatal("the example recipe no longer names you/hello-mod")
	}
	write(t, recipe, []byte(own))
	public, private, err := ed25519.GenerateKey(nil)
	must(t, err)
	key := filepath.Join(t.TempDir(), "signing.seed")
	write(t, key, private.Seed())
	keyring := &signing.Keyring{Revision: 1, Keys: []signing.Key{{
		ID: signing.KeyID(public), Repository: repo, PublicKey: public, Status: signing.Active, IntroducedRevision: 1,
	}}}
	policy, err := json.Marshal(keyring)
	must(t, err)
	write(t, filepath.Join(dir, "keyring.json"), policy)
	output := filepath.Join(t.TempDir(), "release")
	bundle("--key-file", key, "--output", output)

	registry := &fixture{assets: map[int][]byte{}}
	registry.publish(t, output)
	server := httptest.NewServer(registry)
	defer server.Close()
	game, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	profile := filepath.Join(game, "motortown.toml")
	must(t, commands.Init(profile))
	var log bytes.Buffer
	service := commands.Service{
		Source:        &github.Client{APIBaseURL: server.URL, HTTPClient: server.Client(), Keyring: keyring, Credentials: noCredentials{}},
		TrustRevision: 1, Output: &log, Allow: []string{commands.NoScan},
		RuntimeFiles: func(context.Context, string, string) (map[string][]byte, error) { return map[string][]byte{}, nil },
	}
	source, err := resolver.ParseSourceURL(repo + "@latest")
	must(t, err)
	must(t, service.Add(context.Background(), profile, source, commands.Overrides{
		Features: map[string]bool{"count_starts": true}, Config: map[string]any{"interval_seconds": int64(5)},
	}))
	if index := string(read(t, filepath.Join(game, "mtmod/runtime-index.json"))); !strings.Contains(index, `"you.hello-mod"`) {
		t.Fatalf("the host would not start the example: %s", index)
	}
	installed := filepath.Join(game, "mtmod/mods/you.hello-mod/Scripts/main.lua")
	if !bytes.Equal(read(t, installed), read(t, filepath.Join(dir, "mod/Scripts/main.lua"))) {
		t.Fatal("installed main.lua differs")
	}
	var settings struct {
		Config   map[string]any  `json:"config"`
		Features map[string]bool `json:"features"`
	}
	must(t, json.Unmarshal(read(t, filepath.Join(game, "mtmod/config/you.hello-mod.json")), &settings))
	if !settings.Features["count_starts"] || settings.Config["interval_seconds"] != 5.0 || settings.Config["message"] != "Hello from Lua" {
		t.Fatalf("settings %+v", settings)
	}
	if info, err := os.Stat(filepath.Join(game, "mtmod/data/you.hello-mod")); err != nil || !info.IsDir() {
		t.Fatalf("data directory: %v", err)
	}
}
