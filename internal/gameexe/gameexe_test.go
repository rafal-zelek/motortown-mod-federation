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

func program(t *testing.T, target string) gameexe.Program {
	t.Helper()
	result, err := gameexe.For(target)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestClientMustImportItsLoader(t *testing.T) {
	client := program(t, "client")
	for library, want := range map[string]string{
		"DWMAPI.dll":  "",
		"VERSION.dll": "MotorTown-Win64-Shipping.exe: the game EXE does not import dwmapi.dll, so UE4SS would never load; nothing was installed",
	} {
		root := t.TempDir()
		exetest.WriteClient(t, root, hit, "KERNEL32.dll", library)
		err := client.Check(root, map[string][]byte{"GUObjectArray.lua": script})
		if want == "" && err != nil || want != "" && (err == nil || !strings.HasSuffix(err.Error(), want)) {
			t.Fatalf("%s: %v", library, err)
		}
	}
}

func TestFolderMustMatchTarget(t *testing.T) {
	client, server := program(t, "client"), program(t, "dedicated")
	refused := func(err error, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if err == nil || !strings.Contains(err.Error(), part) {
				t.Fatalf("message lacks %q: %v", part, err)
			}
		}
	}
	root := t.TempDir()
	_, err := gameexe.Detect(root)
	refused(err, "neither the game client", "--target client or --target dedicated")
	refused(client.CheckRoot(root), "has no "+gameexe.Client, "nothing was installed")
	if err := server.CheckRoot(root); err != nil {
		t.Fatalf("a server volume that is filled later: %v", err)
	}

	exetest.WriteServer(t, root, nil)
	if target, err := gameexe.Detect(root); target != "dedicated" || err != nil {
		t.Fatalf("server detected as %q, %v", target, err)
	}
	refused(client.CheckRoot(root), `type is "client"`, `holds the program of "dedicated"`, "nothing was installed")

	exetest.WriteClient(t, root, nil)
	_, err = gameexe.Detect(root)
	refused(err, "found both", "--target client or --target dedicated")
	if err := client.CheckRoot(root); err != nil {
		t.Fatal(err)
	}

	root = t.TempDir()
	exetest.WriteClient(t, root, nil)
	if target, err := gameexe.Detect(root); target != "client" || err != nil {
		t.Fatalf("client detected as %q, %v", target, err)
	}
	refused(server.CheckRoot(root), `type is "dedicated"`, `holds the program of "client"`)

	_, err = gameexe.For("server")
	refused(err, `unknown target "server"`)
}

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
		"proxy not imported":   {[]string{"KERNEL32.dll", "dwmapi.dll"}, hit, "the game EXE does not import version.dll, so UE4SS would never load"},
		"no imports":           {nil, hit, "the game EXE does not import version.dll, so UE4SS would never load"},
		"no match":             {[]string{"VERSION.dll"}, near, "GUObjectArray.lua to match once, but it matches 0 times"},
		"two matches":          {[]string{"VERSION.dll"}, append(across, hit...), "matches 2 times"},
		"match cut by the end": {[]string{"VERSION.dll"}, hit[:6], "matches 0 times"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			exetest.WriteServer(t, root, test.code, test.imports...)
			err := program(t, "dedicated").Check(root, map[string][]byte{"GUObjectArray.lua": script})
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
	if present, err := program(t, "dedicated").Present(root); present || err != nil {
		t.Fatalf("server in an empty folder: %t, %v", present, err)
	}
	exetest.WriteServer(t, root, hit, "VERSION.dll")
	if present, err := program(t, "dedicated").Present(root); !present || err != nil {
		t.Fatalf("server not found: %v", err)
	}
	for _, bad := range []string{"return 1", `return ""`, `return "4? 5"`, `return "?? ??"`} {
		if err := program(t, "dedicated").Check(root, map[string][]byte{"bad.lua": []byte(bad)}); err == nil || !strings.Contains(err.Error(), "bad.lua") {
			t.Fatalf("script %q: %v", bad, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(gameexe.Server)), []byte("not a program"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := program(t, "dedicated").Check(root, nil); err == nil || !strings.Contains(err.Error(), "cannot be read as a Windows program") {
		t.Fatalf("broken program: %v", err)
	}
}
