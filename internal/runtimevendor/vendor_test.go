package runtimevendor

import (
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe/exetest"
)

func TestFilesRejectsUnverifiedRuntimes(t *testing.T) {
	root := t.TempDir()
	stock := filepath.Join(root, "ue4ss.zip")
	if err := os.WriteFile(stock, []byte("unknown archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if result, err := Files(t.Context(), root, stock); result != nil || err == nil || !strings.Contains(err.Error(), "does not match pinned UE4SS 4.0.0") {
		t.Fatalf("unknown archive returned %d files, error %v", len(result), err)
	}
	fake := filepath.Join(root, "same-size-archive.zip")
	f, err := os.Create(fake)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(archiveSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Files(t.Context(), root, fake); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("accepted archive with invalid digest: %v", err)
	}

	proxy := filepath.Join(root, Win64Path, "dwmapi.dll")
	if err := os.MkdirAll(filepath.Dir(proxy), 0700); err != nil {
		t.Fatal(err)
	}
	older := []byte("incompatible installation")
	if err := os.WriteFile(proxy, older, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Files(t.Context(), root, ""); err == nil || !strings.Contains(err.Error(), "existing MotorTown/Binaries/Win64/dwmapi.dll") {
		t.Fatalf("accepted incompatible existing loader: %v", err)
	}
	if data, err := os.ReadFile(proxy); err != nil || !bytes.Equal(data, older) {
		t.Fatalf("mismatched installation changed: %v", err)
	}
}

func TestFilesOfficialInstallation(t *testing.T) {
	localZIP := os.Getenv("MTMOD_UE4SS_TEST_ARCHIVE")
	if localZIP == "" {
		t.Skip("set MTMOD_UE4SS_TEST_ARCHIVE to the pinned official UE4SS archive for offline integration testing")
	}
	for proxy, server := range map[string]bool{ServerProxy: true, clientProxy: false} {
		t.Run(proxy, func(t *testing.T) { testOfficialInstallation(t, localZIP, proxy, server) })
	}
}

func testOfficialInstallation(t *testing.T, localZIP, proxy string, server bool) {
	root := t.TempDir()
	if server {
		exetest.WriteServer(t, root, nil, "VERSION.dll")
		// The server never loads this file, so its content does not matter.
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(Win64Path), clientProxy), []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := Files(t.Context(), root, localZIP)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 4 || len(files[Win64Path+"/"+proxy]) == 0 ||
		!bytes.Contains(files[Win64Path+"/ue4ss/UE4SS.dll"], []byte("RestartCurrentMod")) {
		t.Fatalf("unexpected vendor payload: %v", slices.Collect(maps.Keys(files)))
	}
	if os.Getenv("MTMOD_UE4SS_TEST_DOWNLOAD") == "1" {
		downloaded, err := Files(t.Context(), root, "")
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range files {
			if !bytes.Equal(downloaded[name], data) {
				t.Fatalf("downloaded bytes differ for %s", name)
			}
		}
	}
	for name, data := range files {
		filename := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cached, err := Files(ctx, root, "")
	if err != nil {
		t.Fatalf("verified pre-install should not require download: %v", err)
	}
	if len(cached) != len(files) {
		t.Fatalf("verified pre-install yielded %d files, want %d", len(cached), len(files))
	}
	for name, data := range files {
		if !bytes.Equal(cached[name], data) {
			t.Fatalf("pre-installed bytes differ for %s", name)
		}
	}
}
