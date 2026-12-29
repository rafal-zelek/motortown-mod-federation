package commands

import (
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe/exetest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/runtimevendor"
)

const (
	serverProxyPath = "MotorTown/Binaries/Win64/version.dll"
	clientProxyPath = "MotorTown/Binaries/Win64/dwmapi.dll"
	signaturePath   = signaturePrefix + "Test.lua"
)

// provide makes the service install these runtime files.
func provide(svc *Service, files map[string]string) {
	svc.RuntimeFiles = func(context.Context, string, string, string) (map[string][]byte, error) {
		result := map[string][]byte{runtimePrefix + "UE4SS.dll": []byte("runtime")}
		for name, data := range files {
			result[name] = []byte(data)
		}
		return maps.Clone(result), nil
	}
}

func exists(t *testing.T, root, name string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func wantError(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("accepted")
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("message lacks %q: %v", part, err)
		}
	}
}

func TestServerThatCannotLoadUE4SSChangesNothing(t *testing.T) {
	signature := `function Register() return "AA BB ?? DD" end`
	match := "\xaa\xbb\x00\xdd"
	for name, test := range map[string]struct{ code, library, want string }{
		"proxy not imported": {match, "dwmapi.dll", "not import version.dll"},
		"signature missing":  {"other", "VERSION.dll", "matches 0 times"},
		"signature twice":    {match + match, "VERSION.dll", "matches 2 times"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, project := runtimeFixture(t, false)
			root := filepath.Dir(project)
			provide(&svc, map[string]string{serverProxyPath: "proxy", signaturePath: signature})
			exetest.WriteServer(t, root, []byte(test.code), test.library)
			before := mustRead(t, project)
			wantError(t, addRuntimeFixture(t, svc, project), "MotorTownServer-Win64-Shipping.exe", test.want, "nothing was installed")
			if !bytes.Equal(before, mustRead(t, project)) || exists(t, root, serverProxyPath) || exists(t, root, runtimePrefix) || exists(t, root, "mtmod") {
				t.Fatal("refused install changed the server")
			}
		})
	}
}

func TestLockedInstallChecksServerWhenNothingChanged(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	root := filepath.Dir(project)
	provide(&svc, map[string]string{serverProxyPath: "proxy", signaturePath: `function Register() return "AA BB" end`})
	exetest.WriteServer(t, root, []byte("\xaa\xbb"), "VERSION.dll")
	net := observe(t, &svc)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	if out := expectOffline(t, svc, net, project); out != "Installation is already current\n" {
		t.Fatalf("output: %q", out)
	}
	// A game update replaces only the server program.
	for want, program := range map[string][2]string{
		"not import version.dll": {"\xaa\xbb", "KERNEL32.dll"},
		"matches 0 times":        {"\xaa", "VERSION.dll"},
	} {
		exetest.WriteServer(t, root, []byte(program[0]), program[1])
		net.offline = true
		_, err := lockedInstall(t, svc, net, project)
		wantError(t, err, want, "nothing was installed")
	}
}

func TestUnusableServerProgramAddedAfterInstall(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	exetest.WriteServer(t, filepath.Dir(project), nil, "KERNEL32.dll")
	wantError(t, svc.Install(t.Context(), project, true), "not import version.dll", "nothing was installed")
}

func TestUpgradeReplacesOwnedProxy(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	root := filepath.Dir(project)
	provide(&svc, map[string]string{clientProxyPath: "official proxy", signaturePrefix + "GUObjectArray.lua": "old"})
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	exetest.WriteServer(t, root, nil, "VERSION.dll")
	provide(&svc, map[string]string{serverProxyPath: "proxy"})
	// As after replacing mtpm itself.
	forgetVerification(t, project)
	wantError(t, svc.Install(t.Context(), project, true), "differ from lock", "This folder gets version.dll", "without --locked")
	if !exists(t, root, clientProxyPath) || exists(t, root, serverProxyPath) {
		t.Fatal("refused install changed the server")
	}
	if err := svc.Install(t.Context(), project, false); err != nil {
		t.Fatal(err)
	}
	if exists(t, root, clientProxyPath) || exists(t, root, signaturePrefix+"GUObjectArray.lua") || !exists(t, root, serverProxyPath) {
		t.Fatal("old loader files were not replaced")
	}
	if err := svc.Install(t.Context(), project, true); err != nil {
		t.Fatal(err)
	}
}

func TestForeignServerProxyIsRefused(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	root := filepath.Dir(project)
	provide(&svc, map[string]string{serverProxyPath: "proxy"})
	exetest.WriteServer(t, root, nil, "VERSION.dll")
	target := filepath.Join(root, filepath.FromSlash(serverProxyPath))
	if err := os.WriteFile(target, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	wantError(t, addRuntimeFixture(t, svc, project), serverProxyPath, "unmanaged installation")
	if string(mustRead(t, target)) != "foreign" {
		t.Fatal("foreign proxy changed")
	}
}

func TestDoctorReportsLoader(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	root := filepath.Dir(project)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	doctor := func() (string, error) {
		var out bytes.Buffer
		svc.Output = &out
		err := svc.Doctor(project)
		return out.String(), err
	}
	write := func(name, data string, age time.Duration) {
		filename := filepath.Join(root, filepath.FromSlash(name))
		if err := os.WriteFile(filename, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		// Ages are relative to the install, which was just now.
		when := time.Now().Add(time.Minute - age)
		if err := os.Chtimes(filename, when, when); err != nil {
			t.Fatal(err)
		}
	}
	const loaderLog, ue4ssLog = runtimevendor.Win64Path + "/mtmod-loader.log", runtimePrefix + "UE4SS.log"
	const fatal = "Fatal Error: AOB scans could not be completed because of the following reasons:\n"
	const idle = "UE4SS.log is missing or older than the last install"

	if out, err := doctor(); err != nil || !strings.Contains(out, idle) {
		t.Fatalf("never started: %q, %v", out, err)
	}
	write(ue4ssLog, fatal, time.Hour)
	write(loaderLog, "old", time.Hour)
	if out, err := doctor(); err != nil || !strings.Contains(out, idle) {
		t.Fatalf("logs from before the install: %q, %v", out, err)
	}
	write(ue4ssLog, "Event loop start\n", 0)
	if out, err := doctor(); err != nil || strings.Contains(out, idle) {
		t.Fatalf("working server: %q, %v", out, err)
	}
	write(ue4ssLog, fatal, 0)
	_, err := doctor()
	wantError(t, err, "AOB scans could not be completed")
	write(loaderLog, "cannot load ue4ss\\UE4SS.dll (GetLastError 126)\r\n", 0)
	_, err = doctor()
	wantError(t, err, "mtmod-loader.log: cannot load ue4ss\\UE4SS.dll (GetLastError 126)")
}
