package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

// forgetVerification makes the next locked install verify over the network.
func forgetVerification(t *testing.T, project string) {
	t.Helper()
	editState(t, project, func(state *targetState) { state.Verified = nil })
}

func editState(t *testing.T, project string, edit func(*targetState)) {
	t.Helper()
	p := &profile{ownershipPath: filepath.Join(filepath.Dir(project), ".mtpm", "ownership.json")}
	state, err := loadState(p)
	if err != nil {
		t.Fatal(err)
	}
	edit(&state)
	if err := saveState(p, state); err != nil {
		t.Fatal(err)
	}
}

func editIndex(t *testing.T, project string, edit func(*ownership.Index)) {
	t.Helper()
	filename := filepath.Join(filepath.Dir(project), ".mtpm", "ownership.json")
	index, err := ownership.Load(filename)
	if err != nil {
		t.Fatal(err)
	}
	edit(&index)
	data, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
}

type network struct {
	t         *testing.T
	transport http.RoundTripper
	offline   bool
	noAPI     bool // fail the test on any REST API request
	requests  int
}

func (n *network) RoundTrip(request *http.Request) (*http.Response, error) {
	n.requests++
	if n.offline {
		n.t.Errorf("network request: %s", request.URL)
		return nil, errors.New("offline")
	}
	if n.noAPI && strings.HasPrefix(request.URL.Path, "/repos/") {
		n.t.Errorf("REST API request: %s", request.URL)
	}
	return n.transport.RoundTrip(request)
}

// observe routes every request of the service, VirusTotal and the default
// transport through one recorder.
func observe(t *testing.T, svc *Service) *network {
	t.Helper()
	client := svc.Source.(*github.Client)
	net := &network{t: t, transport: client.HTTPClient.Transport}
	client.HTTPClient = &http.Client{Transport: net}
	svc.VT = &vt.Client{BaseURL: "http://127.0.0.1:1", HTTPClient: &http.Client{Transport: net}}
	previous := http.DefaultTransport
	http.DefaultTransport = net
	t.Cleanup(func() { http.DefaultTransport = previous })
	return net
}

// lockedInstall runs install --locked and reports whether it used the network.
// It must never use the REST API.
func lockedInstall(t *testing.T, svc Service, net *network, project string) (bool, error) {
	t.Helper()
	before := net.requests
	net.noAPI = true
	defer func() { net.noAPI = false }()
	err := svc.Install(t.Context(), project, true)
	return net.requests > before, err
}

func expectOffline(t *testing.T, svc Service, net *network, project string) string {
	t.Helper()
	out := &bytes.Buffer{}
	svc.Output, svc.VTKey = out, []byte("fixture-key")
	provider := svc.RuntimeFiles
	svc.RuntimeFiles = func(context.Context, string, string) (map[string][]byte, error) {
		t.Error("UE4SS requested by an unchanged install")
		return nil, errors.New("offline")
	}
	net.offline = true
	defer func() { net.offline, svc.RuntimeFiles = false, provider }()
	if _, err := lockedInstall(t, svc, net, project); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func installedFixture(t *testing.T) (Service, *network, string) {
	t.Helper()
	svc, _, project := newFixture(t)
	net := observe(t, &svc)
	if err := addLegacyFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	return svc, net, project
}

func TestLockedInstallUnchangedNeedsNoNetwork(t *testing.T) {
	svc, net, project := installedFixture(t)
	root := filepath.Dir(project)
	lock := mustRead(t, filepath.Join(root, "server.lock"))
	for range 2 {
		if out := expectOffline(t, svc, net, project); out != "Installation is already current\n" {
			t.Fatalf("output: %q", out)
		}
	}
	if !bytes.Equal(lock, mustRead(t, filepath.Join(root, "server.lock"))) {
		t.Fatal("lock rewritten")
	}
}

func TestLockedInstallUsesNetworkAfterChanges(t *testing.T) {
	target := func(project string) string { return filepath.Join(filepath.Dir(project), "mods", "demo", "mod.dll") }
	write := func(t *testing.T, name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		name, want string // want: the error; empty means success
		change     func(*testing.T, *Service, string)
	}{
		{"first install on a target", "", func(t *testing.T, _ *Service, project string) {
			for _, name := range []string{".mtpm", "mods"} {
				if err := os.RemoveAll(filepath.Join(filepath.Dir(project), name)); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"profile bytes", "", func(t *testing.T, _ *Service, project string) {
			write(t, project, append(mustRead(t, project), "# note\n"...))
		}},
		{"lock bytes", "", func(t *testing.T, _ *Service, project string) {
			name := filepath.Join(filepath.Dir(project), "server.lock")
			write(t, name, append(mustRead(t, name), "# note\n"...))
		}},
		{"deleted file", "", func(t *testing.T, _ *Service, project string) {
			if err := os.Remove(target(project)); err != nil {
				t.Fatal(err)
			}
		}},
		{"edited file", "modified or unowned", func(t *testing.T, _ *Service, project string) {
			write(t, target(project), []byte("operator"))
		}},
		{"uninstalled", "", func(t *testing.T, svc *Service, project string) {
			if err := svc.Uninstall(t.Context(), project); err != nil {
				t.Fatal(err)
			}
		}},
		{"another installer", "", func(t *testing.T, _ *Service, project string) {
			editState(t, project, func(state *targetState) { state.Verified.Installer = "older" })
		}},
		{"state of an older mtpm", "", func(t *testing.T, _ *Service, project string) { forgetVerification(t, project) }},
		{"strict", "compatibility", func(_ *testing.T, svc *Service, _ string) { svc.Strict = true }},
		{"signing key expired", "expired", func(_ *testing.T, svc *Service, _ string) {
			past := svc.Keyring.Keys[0]
			end := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
			past.NotAfter = &end
			svc.Keyring.Keys[0] = past
		}},
		{"signing key revoked in a newer keyring", "revoked", func(_ *testing.T, svc *Service, _ string) {
			svc.Keyring.Revision, svc.TrustRevision = 2, 2
			svc.Keyring.Keys[0].Status = signing.Revoked
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, net, project := installedFixture(t)
			test.change(t, &svc, project)
			used, err := lockedInstall(t, svc, net, project)
			if !used {
				t.Fatalf("no network access: %v", err)
			}
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("want %q, got %v", test.want, err)
			}
			if test.want == "" {
				expectOffline(t, svc, net, project)
			}
		})
	}
}

func TestLockedInspectionNeedsNoAPI(t *testing.T) {
	svc, net, project := installedFixture(t)
	net.noAPI = true
	before := net.requests
	for _, mode := range []struct{ plan, findings bool }{{}, {plan: true}, {findings: true}} {
		if err := svc.Inspect(t.Context(), project, true, mode.plan, mode.findings); err != nil {
			t.Fatalf("%+v: %v", mode, err)
		}
	}
	if got := net.requests - before; got != 9 {
		t.Fatalf("%d requests, want manifest, signature and package for each command", got)
	}
}

// The author can sign other contents under the same tag. The pinned manifest
// digest refuses them, whatever the tag names now.
func TestLockedInstallRefusesResignedRelease(t *testing.T) {
	svc, registry, project := newFixture(t)
	net := observe(t, &svc)
	if err := addLegacyFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	rewritePackages(t, registry, func(pkg *manifest.PackageManifest) { pkg.License = "MIT" })
	forgetVerification(t, project)
	if used, err := lockedInstall(t, svc, net, project); !used || err == nil || !strings.Contains(err.Error(), "differs from lock") {
		t.Fatalf("network=%v: %v", used, err)
	}
}

func TestLockedInstallNewKeyringRevision(t *testing.T) {
	svc, net, project := installedFixture(t)
	name := filepath.Join(filepath.Dir(project), "server.lock")
	lock := mustRead(t, name)
	svc.Keyring.Revision, svc.TrustRevision = 2, 2
	if used, err := lockedInstall(t, svc, net, project); !used || err != nil {
		t.Fatalf("network=%v: %v", used, err)
	}
	if !bytes.Equal(lock, mustRead(t, name)) {
		t.Fatal("locked install rewrote the lock")
	}
	expectOffline(t, svc, net, project)
	// The target remembers the newer policy although the lock does not.
	svc.Keyring.Revision, svc.TrustRevision = 1, 1
	if used, err := lockedInstall(t, svc, net, project); used || err == nil || !strings.Contains(err.Error(), "already used on this target") {
		t.Fatalf("network=%v: %v", used, err)
	}
}

func TestLockedInstallRefusesProfileDisagreement(t *testing.T) {
	dependency := func(edit func(*manifest.Dependency)) func(*manifest.Project) {
		return func(p *manifest.Project) {
			dep := p.Dependencies[fixtureID]
			edit(&dep)
			p.Dependencies[fixtureID] = dep
		}
	}
	for name, edit := range map[string]func(*manifest.Project){
		"version": dependency(func(d *manifest.Dependency) { d.Version = "1.1.0" }),
		"source":  dependency(func(d *manifest.Dependency) { d.Source = "github:other/repository" }),
		"feature": dependency(func(d *manifest.Dependency) { d.Features = map[string]bool{"startup": true} }),
		"config":  dependency(func(d *manifest.Dependency) { d.Config = map[string]any{"a": 1} }),
		"added": func(p *manifest.Project) {
			p.Dependencies["publisher.other"] = p.Dependencies[fixtureID]
		},
		"removed": func(p *manifest.Project) { delete(p.Dependencies, fixtureID) },
	} {
		t.Run(name, func(t *testing.T) {
			svc, net, project := installedFixture(t)
			editRuntimeProfile(t, project, edit)
			net.offline = true
			if _, err := lockedInstall(t, svc, net, project); err == nil || !strings.Contains(err.Error(), "profile and lock disagree") {
				t.Fatal(err)
			}
		})
	}
}

func TestLockedInstallRefusesRemovedOverride(t *testing.T) {
	svc, _, project := newFixture(t)
	if err := addLegacyFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	editRuntimeProfile(t, project, func(p *manifest.Project) {
		dep := p.Dependencies[fixtureID]
		dep.Features = map[string]bool{"startup": true}
		p.Dependencies[fixtureID] = dep
	})
	if err := svc.Install(t.Context(), project, false); err != nil {
		t.Fatal(err)
	}
	editRuntimeProfile(t, project, func(p *manifest.Project) {
		dep := p.Dependencies[fixtureID]
		dep.Features = nil
		p.Dependencies[fixtureID] = dep
	})
	if err := svc.Install(t.Context(), project, true); err == nil || !strings.Contains(err.Error(), "profile and lock disagree") {
		t.Fatal(err)
	}
}

func TestLockDisagreementFollowsTransitiveDependencies(t *testing.T) {
	project := manifest.Project{Dependencies: map[string]manifest.Dependency{"a.mod": {Version: "1.0.0", Source: "github:o/r"}}}
	lock := manifest.Lock{Packages: []manifest.LockedPackage{
		{ID: "a.mod", Version: "1.0.0", Source: "github:o/r", DependsOn: []string{"b.mod@1.0.0"}},
		{ID: "b.mod", Version: "1.0.0", Source: "github:o/r"},
	}}
	if err := lockDisagreement(project, lock); err != nil {
		t.Fatal(err)
	}
	lock.Packages[0].DependsOn = nil
	if err := lockDisagreement(project, lock); err == nil || !strings.Contains(err.Error(), "b.mod is locked but no longer declared") {
		t.Fatal(err)
	}
}

func TestUnchangedLockedInstallKeepsLocalChecks(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	net := observe(t, &svc)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(project)
	data := filepath.Join(root, "mtmod", "data", fixtureID)
	if err := os.Remove(data); err != nil {
		t.Fatal(err)
	}
	expectOffline(t, svc, net, project)
	if info, err := os.Stat(data); err != nil || !info.IsDir() {
		t.Fatalf("data directory not restored: %v", err)
	}

	net.offline = true
	mods := filepath.Join(root, filepath.FromSlash(runtimePrefix+"Mods/mods.txt"))
	registrations := mustRead(t, mods)
	for line, want := range map[string]string{"Keybinds : 1": "Keybinds", "MTModHost : 0": "conflicts"} {
		if err := os.WriteFile(mods, append(slices.Clone(registrations), line+"\n"...), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := lockedInstall(t, svc, net, project); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", line, err)
		}
	}
}

func TestUnchangedLockedInstallRefusesLegacyMod(t *testing.T) {
	svc, project, _ := legacyFixture(t, "OldMod")
	net := observe(t, &svc)
	if err := addLegacyFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	writeLegacy(t, project, "OldMod/enabled.txt", "")
	net.offline = true
	if _, err := lockedInstall(t, svc, net, project); err == nil || !strings.Contains(err.Error(), "replaces OldMod") {
		t.Fatal(err)
	}
}

func TestUnchangedLockedInstallAppliesNewSecrets(t *testing.T) {
	svc, _, project := newFixture(t)
	net := observe(t, &svc)
	t.Setenv("FIXTURE_SECRET", "first")
	editRuntimeProfile(t, project, func(p *manifest.Project) {
		p.Secrets = map[string]string{"server.json#/key": "env:FIXTURE_SECRET"}
	})
	if err := addLegacyFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FIXTURE_SECRET", "second")
	if out := expectOffline(t, svc, net, project); !strings.Contains(out, "secret settings updated") || strings.Contains(out, "second") {
		t.Fatalf("output: %q", out)
	}
	if got := mustRead(t, filepath.Join(filepath.Dir(project), "server.json")); !bytes.Contains(got, []byte("second")) {
		t.Fatalf("secret not applied: %s", got)
	}
	if out := expectOffline(t, svc, net, project); out != "Installation is already current\n" {
		t.Fatalf("output: %q", out)
	}
}

func TestLockedInstallWithReadOnlyProfile(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions do not prevent writes")
	}
	svc, _, source := newFixture(t)
	net := observe(t, &svc)
	if err := addLegacyFixture(t, svc, source); err != nil {
		t.Fatal(err)
	}
	profiles := t.TempDir()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(profiles, "server.toml")
	for name, data := range map[string][]byte{
		project:                                mustRead(t, source),
		filepath.Join(profiles, "server.lock"): mustRead(t, filepath.Join(filepath.Dir(source), "server.lock")),
	} {
		if err := os.WriteFile(name, data, 0400); err != nil {
			t.Fatal(err)
		}
	}
	// Profile bytes are only recorded, so the root is set before mounting.
	if err := os.Chmod(project, 0600); err != nil {
		t.Fatal(err)
	}
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Target.Root = root })
	if err := os.Chmod(profiles, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(profiles, 0700) })
	lockName := filepath.Join(profiles, "server.lock")
	lock := mustRead(t, lockName)
	// A newer policy revision used to rewrite the lock.
	svc.Keyring.Revision, svc.TrustRevision = 2, 2
	if used, err := lockedInstall(t, svc, net, project); !used || err != nil {
		t.Fatalf("network=%v: %v", used, err)
	}
	expectOffline(t, svc, net, project)
	if !bytes.Equal(lock, mustRead(t, lockName)) {
		t.Fatal("lock rewritten")
	}
	if _, err := lockfile.Decode(lock); err != nil {
		t.Fatal(err)
	}
}

func TestToggledHotReloadIsADisagreement(t *testing.T) {
	svc, project := runtimeFixture(t, false)
	net := observe(t, &svc)
	if err := addRuntimeFixture(t, svc, project); err != nil {
		t.Fatal(err)
	}
	editRuntimeProfile(t, project, func(p *manifest.Project) { p.Runtime.HotReload = true })
	net.offline = true
	if _, err := lockedInstall(t, svc, net, project); err == nil || !strings.Contains(err.Error(), "runtime.hot_reload differs") {
		t.Fatal(err)
	}
}
