package archive

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const sampleManifest = `version = "1.2.3"
id = "test.mod"
schema = "motortown/package/v1"

[engine]
game = "MotorTown"

[[managed_paths]]
strategy = "file"
target = "fixture"
source = "z.sh"
`

func TestPackReproducible(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "mod.toml")
	for name, contents := range map[string]string{"mod.toml": sampleManifest, "z.sh": "#!/bin/sh\nprintf fixture\n", "e\u0301.txt": "payload\n", "native": "native payload fixture"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	epoch := time.Date(2026, 12, 22, 3, 4, 6, 0, time.UTC)
	spec := PackSpec{Root: root, ManifestFile: path, ManifestPath: "metadata/mod.toml",
		Output: filepath.Join(t.TempDir(), "mod.zip"), Epoch: epoch, Executables: []string{"native"}}
	if err := ReproCheck(spec); err != nil {
		t.Fatal(err)
	}
	first, err := Build(spec)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.OpenReader(spec.Output)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var names []string
	for _, file := range reader.File {
		names = append(names, file.Name)
		want := fs.FileMode(0644)
		if file.Name == "z.sh" || file.Name == "native" {
			want = 0755
		}
		if file.Mode() != want || file.Method != zip.Deflate || len(file.Extra) > 0 || !file.Modified.Equal(epoch) {
			t.Fatalf("entry %s mode %o method %d extra %x timestamp %s", file.Name, file.Mode(), file.Method, file.Extra, file.Modified)
		}
	}
	if want := []string{"metadata/mod.toml", "native", "z.sh", "é.txt"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("entries %q, want %q", names, want)
	}
	_, raw, err := ReadPackage(&reader.Reader, spec.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(raw, []byte(sampleManifest)) {
		t.Fatal("package includes noncanonical source bytes")
	}
	secondPath := filepath.Join(t.TempDir(), "independent.zip")
	spec.Output = secondPath
	for _, name := range []string{"mod.toml", "z.sh", "e\u0301.txt", "native"} {
		if err := os.Chmod(filepath.Join(root, name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	second, err := Build(spec)
	if err != nil || second != first {
		t.Fatalf("independent pack differs: %+v / %+v, %v", first, second, err)
	}
	spec.Executables = append(spec.Executables, "absent")
	if _, err := Build(spec); err == nil {
		t.Fatal("accepted nonexistent executable entry")
	}
	spec.Output = filepath.Join(root, "rejected.zip")
	if _, err := Build(spec); err == nil {
		t.Fatal("accepted output under package source directory")
	}
}

func TestRejectUnsafeZipPaths(t *testing.T) {
	for _, test := range []struct {
		description string
		names       []string
		mode        fs.FileMode
	}{
		{"absolute", []string{"/file"}, 0644},
		{"traversal", []string{"ok/../file"}, 0644},
		{"backslash", []string{`ok\file`}, 0644},
		{"symlink", []string{"link"}, fs.ModeSymlink | 0777},
		{"duplicate", []string{"same", "same"}, 0644},
		{"collision", []string{"Root/a", "root/b"}, 0644},
		{"shadow", []string{"parent", "parent/file"}, 0644},
		{"decomposed", []string{"e\u0301.txt"}, 0644},
		{"reserved", []string{"root/CON.txt"}, 0644},
	} {
		t.Run(test.description, func(t *testing.T) {
			var buffer bytes.Buffer
			writer := zip.NewWriter(&buffer)
			for _, name := range test.names {
				header := &zip.FileHeader{Name: name}
				header.SetMode(test.mode)
				if _, err := writer.CreateHeader(header); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			reader, err := zip.NewReader(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()))
			if err != nil {
				if err == zip.ErrInsecurePath {
					return
				}
				t.Fatal(err)
			}
			if err := ValidateEntries(reader); err == nil {
				t.Fatalf("accepted unsafe entries %q", test.names)
			}
		})
	}
}
