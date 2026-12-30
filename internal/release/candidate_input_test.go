package release

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

func TestExtractCandidateInputPreservesPayloadModesAndEmptyDirectories(t *testing.T) {
	root := t.TempDir()
	archiveFile, err := os.Create(filepath.Join(root, "dedicated.zip"))
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(archiveFile)
	for _, entry := range []struct {
		name string
		mode os.FileMode
		data string
	}{
		{"payload/empty/", os.ModeDir | 0750, ""},
		{"payload/bin/start.sh", 0755, "#!/bin/sh\n"},
		{"payload/config.toml", 0640, "name = 'test'\n"},
		{"mod.toml", 0644, "ignored"},
	} {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Store}
		header.SetMode(entry.mode)
		body, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := body.Write([]byte(entry.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}
	verified := Verified{Root: manifest.ReleaseRoot{Artifacts: []manifest.ReleaseArtifact{{PackageID: "example.mod", PackagePath: "dedicated", Asset: "dedicated.zip", Version: "1.0.0-rc.1"}}}}
	output := filepath.Join(root, "input")
	if _, _, err := ExtractCandidateInput(root, verified, "dedicated", "example.mod", output); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		path    string
		mode    os.FileMode
		content string
	}{
		{"empty", 0750, ""}, {"bin/start.sh", 0755, "#!/bin/sh\n"}, {"config.toml", 0640, "name = 'test'\n"},
	} {
		path := filepath.Join(output, entry.path)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != entry.mode {
			t.Errorf("%s mode = %o, want %o", entry.path, info.Mode().Perm(), entry.mode)
		}
		if !info.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != entry.content {
				t.Errorf("%s content differs", entry.path)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(output, "mod.toml")); !os.IsNotExist(err) {
		t.Fatalf("metadata leaked to build input: %v", err)
	}
}

func TestPromotionKeepsCandidateArchiveModes(t *testing.T) {
	root := t.TempDir()
	var candidate bytes.Buffer
	writer := zip.NewWriter(&candidate)
	// No shebang: only the ZIP header can mark the binary executable.
	for name, mode := range map[string]os.FileMode{"payload/bin/tool": 0755, "payload/Scripts/main.lua": 0644} {
		header := &zip.FileHeader{Name: name, Method: zip.Store}
		header.SetMode(mode)
		body, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := body.Write([]byte("\x7fELF\x02\x01\x01\x00")); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dedicated.zip"), candidate.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	verified := Verified{Root: manifest.ReleaseRoot{Artifacts: []manifest.ReleaseArtifact{{PackageID: "example.mod", PackagePath: "dedicated", Asset: "dedicated.zip", Version: "1.0.0-rc.1"}}}}
	input := filepath.Join(root, "input")
	_, executables, err := ExtractCandidateInput(root, verified, "dedicated", "example.mod", input)
	if err != nil {
		t.Fatal(err)
	}
	// Behave like a filesystem without exec bits, on every platform.
	for _, name := range []string{"bin/tool", "Scripts/main.lua"} {
		if err := os.Chmod(filepath.Join(input, filepath.FromSlash(name)), 0644); err != nil {
			t.Fatal(err)
		}
	}
	recipe := filepath.Join(root, "creator-release.toml")
	if err := os.WriteFile(recipe, []byte(`[mod]
id = "example.mod"
name = "Example"
repository = "https://github.com/acme/game-mod"
target = "dedicated"
version = "1.0.0"
[entrypoints]
lua = "Scripts/main.lua"
[compatibility]
mod_loader = "1.x"
`), 0644); err != nil {
		t.Fatal(err)
	}
	spec, cleanup, err := LoadCreatorRecipe(recipe, input, RecipeOptions{
		Commit: strings.Repeat("a", 40), OutputDir: filepath.Join(root, "stable"), InputExecutables: executables,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	result, err := Bundle(t.Context(), spec.RecipeInputDir(), spec, BundleOptions{OutputDir: filepath.Join(root, "stable")})
	if err != nil {
		t.Fatal(err)
	}
	promoted, err := zip.OpenReader(filepath.Join(filepath.Dir(result.ReleaseRootPath), "dedicated.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer promoted.Close()
	for name, want := range map[string]fs.FileMode{"payload/bin/tool": 0755, "payload/Scripts/main.lua": 0644} {
		info, err := fs.Stat(promoted, name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Errorf("%s mode = %o, want %o", name, info.Mode(), want)
		}
	}
}
