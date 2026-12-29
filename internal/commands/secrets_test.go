package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

func TestOperatorSecretsStayInTargetConfig(t *testing.T) {
	svc, _, project := newFixture(t)
	root := filepath.Dir(project)
	cfg := filepath.Join(root, "settings.json")
	source := filepath.Join(root, "injected-secret")
	t.Setenv("MTPM_TEST_TOKEN", "env credential")
	if err := os.WriteFile(source, []byte("file credential\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`{"unchanged":9007199254740993,"auth":{"token":"old credential"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	fileReference := filepath.ToSlash(source)
	if !strings.HasPrefix(fileReference, "/") {
		fileReference = "/" + fileReference
	}
	desired := string(mustRead(t, project)) + "\n[secrets]\n" +
		"\"settings.json#/auth/token\" = \"env:MTPM_TEST_TOKEN\"\n" +
		"\"settings.json#/auth/file\" = " + quote("file:"+fileReference) + "\n"
	if err := os.WriteFile(project, []byte(desired), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := svc.Inspect(ctx, project, false, true, false); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(mustRead(t, cfg), []byte("env credential")) {
		t.Fatal("plan rendered an external secret into the target")
	}
	if err := svc.Install(ctx, project, false); err != nil {
		t.Fatal(err)
	}
	target := mustRead(t, cfg)
	for _, match := range []string{"env credential", "file credential", "9007199254740993"} {
		if !bytes.Contains(target, []byte(match)) {
			t.Fatalf("destination missing %q", match)
		}
	}
	info, err := os.Stat(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatalf("secret destination mode %o exposes it to other users", info.Mode().Perm())
	}
	for _, location := range []string{project, filepath.Join(root, "server.lock"), filepath.Join(root, ".mtpm", "ownership.json")} {
		data := mustRead(t, location)
		if bytes.Contains(data, []byte("credential")) {
			t.Fatalf("credential persisted in %s", location)
		}
	}
	if err := svc.Uninstall(ctx, project); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mustRead(t, cfg), target) {
		t.Fatal("uninstall altered operator JSON settings")
	}
}

func TestOperatorSecretsRejectPackageOwnershipOverlap(t *testing.T) {
	svc, _, project := newFixture(t)
	t.Setenv("MTPM_TEST_TOKEN", "env credential")
	desired := string(mustRead(t, project)) + "\n[secrets]\n" +
		"\"mods/demo/settings.json#/token\" = \"env:MTPM_TEST_TOKEN\"\n"
	if err := os.WriteFile(project, []byte(desired), 0600); err != nil {
		t.Fatal(err)
	}
	source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}
	err := svc.Add(context.Background(), project, source, Overrides{})
	if err == nil || !strings.Contains(err.Error(), "overlaps ownership") || strings.Contains(err.Error(), "env credential") {
		t.Fatalf("overlap error %v", err)
	}
	for _, path := range []string{"server.lock", filepath.Join("mods", "demo", "settings.json"), filepath.Join("mods", "demo", "mod.dll")} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(project), path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected result at %s: %v", path, err)
		}
	}
}

func quote(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}
