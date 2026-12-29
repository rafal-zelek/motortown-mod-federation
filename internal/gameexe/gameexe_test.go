package gameexe_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe"
	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe/exetest"
)

// script has a wildcard before and after its longest run.
var script = []byte("-- return \"00 00\"\nfunction Register()\n  return \"89 ?? 48 8D 0D ?? 7F\"\nend\nfunction OnMatchFound(a) return a end\n")

var hit = []byte{0x89, 0x01, 0x48, 0x8D, 0x0D, 0x02, 0x7F}

func TestCheckServer(t *testing.T) {
	near := []byte{0x89, 0x01, 0x48, 0x8D, 0x0D, 0x02, 0x7E}
	// Blocks of 1 MiB are read; this match lies across two of them.
	across := append(bytes.Repeat([]byte{0x90}, 1<<20+3), hit...)
	for name, test := range map[string]struct {
		imports []string
		code    []byte
		want    string
	}{
		"one match":            {[]string{"KERNEL32.dll", "VERSION.dll"}, append(near, hit...), ""},
		"match across blocks":  {[]string{"version.DLL"}, across, ""},
		"proxy not imported":   {[]string{"KERNEL32.dll", "dwmapi.dll"}, hit, "expected it to import version.dll"},
		"no imports":           {nil, hit, "expected it to import version.dll"},
		"no match":             {[]string{"VERSION.dll"}, near, "GUObjectArray.lua to match once, but it matches 0 times"},
		"two matches":          {[]string{"VERSION.dll"}, append(across, hit...), "matches 2 times"},
		"match cut by the end": {[]string{"VERSION.dll"}, hit[:6], "matches 0 times"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			exetest.WriteServer(t, root, test.code, test.imports...)
			err := gameexe.CheckServer(root, "version.dll", map[string][]byte{"GUObjectArray.lua": script})
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted")
			}
			for _, want := range []string{"MotorTownServer-Win64-Shipping.exe", test.want, "nothing was installed"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("message lacks %q: %v", want, err)
				}
			}
		})
	}
}

func TestCheckServerRefusesWhatItCannotRead(t *testing.T) {
	root := t.TempDir()
	if present, err := gameexe.HasServer(root); present || err != nil {
		t.Fatalf("server in an empty folder: %t, %v", present, err)
	}
	exetest.WriteServer(t, root, hit, "VERSION.dll")
	if present, err := gameexe.HasServer(root); !present || err != nil {
		t.Fatalf("server not found: %v", err)
	}
	for _, bad := range []string{"return 1", `return ""`, `return "4? 5"`, `return "?? ??"`} {
		if err := gameexe.CheckServer(root, "version.dll", map[string][]byte{"bad.lua": []byte(bad)}); err == nil || !strings.Contains(err.Error(), "bad.lua") {
			t.Fatalf("script %q: %v", bad, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(gameexe.Server)), []byte("not a program"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := gameexe.CheckServer(root, "version.dll", nil); err == nil || !strings.Contains(err.Error(), "cannot be read as a Windows program") {
		t.Fatalf("broken program: %v", err)
	}
}
