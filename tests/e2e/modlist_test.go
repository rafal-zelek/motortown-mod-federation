package e2e

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// One release envelope carries several mods, and an operator picks one of them
// by the package path, which is its ID.
func TestModListIsInstalledByID(t *testing.T) {
	for _, name := range []string{"MOTORTOWN_GITHUB_TOKEN", "MOTORTOWN_VT_API_KEY"} {
		t.Setenv(name, "")
	}
	work := t.TempDir()
	recipe := "version = \"1.0.0\"\nrepository = \"" + repo + "\"\n"
	for _, id := range []string{"you.a", "you.b"} {
		recipe += "[[mods]]\nid = \"" + id + "\"\nname = \"" + id + "\"\n[mods.compatibility]\nmod_loader = \"1.x\"\n[mods.entrypoints]\nlua = \"Scripts/main.lua\"\n"
		must(t, os.MkdirAll(filepath.Join(work, "in", id, "Scripts"), 0755))
		write(t, filepath.Join(work, "in", id, "Scripts/main.lua"), []byte("return '"+id+"'\n"))
	}
	write(t, filepath.Join(work, "creator-release.toml"), []byte(recipe))
	spec, cleanup, err := release.LoadCreatorRecipe(filepath.Join(work, "creator-release.toml"), filepath.Join(work, "in"),
		release.RecipeOptions{Commit: strings.Repeat("a", 40), VT: "off"})
	must(t, err)
	defer cleanup()
	output := filepath.Join(work, "release")
	_, err = release.Bundle(t.Context(), spec.RecipeInputDir(), spec, release.BundleOptions{OutputDir: output})
	must(t, err)

	sigstore := attesttest.New(t, "sigstore")
	registry := &fixture{sigstore: sigstore, assets: map[int][]byte{}}
	registry.publish(t, output)
	server := httptest.NewServer(registry)
	defer server.Close()
	game, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	profile := filepath.Join(game, "motortown.toml")
	must(t, commands.Init(profile, "dedicated"))
	var log bytes.Buffer
	trust := attest.NewVerifier(attest.Roots{Override: sigstore.Root()})
	service := commands.Service{
		Source: &github.Client{APIBaseURL: server.URL, HTTPClient: server.Client(), Trust: trust, Credentials: noCredentials{}},
		Trust:  trust, Output: &log, Allow: []string{commands.NoScan},
		RuntimeFiles: func(context.Context, string, string, string) (map[string][]byte, error) {
			return map[string][]byte{}, nil
		},
	}
	add := func(raw string) error {
		source, err := resolver.ParseSourceURL(raw)
		must(t, err)
		return service.Add(context.Background(), profile, source, commands.Overrides{})
	}
	if err := add(repo + "@latest"); err == nil || !strings.Contains(err.Error(), "specify a package path") {
		t.Fatalf("added one of two mods without a choice: %v", err)
	}
	must(t, add(repo+"/you.b@latest"))
	must(t, add(repo+"/you.a@1.0.0"))
	for _, id := range []string{"you.a", "you.b"} {
		if !strings.Contains(string(read(t, filepath.Join(game, "mtmod/mods", id, "Scripts/main.lua"))), id) {
			t.Fatalf("%s: wrong files installed", id)
		}
	}
}
