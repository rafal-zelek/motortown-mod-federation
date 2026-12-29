package release

import (
	"archive/zip"
	"os"
	"path/filepath"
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
	if _, err := ExtractCandidateInput(root, verified, "dedicated", "example.mod", output); err != nil {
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
		if info.Mode().Perm() != entry.mode {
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
