package client

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe/exetest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

const (
	repo    = "author/mods"
	modID   = "author.lights"
	otherID = "author.radio"
	win64   = "MotorTown/Binaries/Win64/"
	luaDir  = win64 + "ue4ss/Mods/"
)

// fakeGitHub answers for all hosts. Any request to an address that a test did
// not set is a 404, and one to a host outside the allowed ones fails the test.
type fakeGitHub struct {
	t        *testing.T
	mu       sync.Mutex
	files    map[string][]byte
	answer   map[string]func(*http.Request) (*http.Response, error)
	requests []string
	offline  bool
}

func (g *fakeGitHub) RoundTrip(req *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	address := req.URL.String()
	g.requests = append(g.requests, address)
	switch req.URL.Host {
	case "raw.githubusercontent.com", "github.com", "release-assets.githubusercontent.com":
	default:
		g.t.Errorf("contacted %s", address)
	}
	if g.offline {
		return nil, errors.New("no route to host")
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	if answer := g.answer[address]; answer != nil {
		return answer(req)
	}
	data, ok := g.files[address]
	if !ok {
		return reply(req, http.StatusNotFound, nil), nil
	}
	etag := `"` + digest(data) + `"`
	if req.Header.Get("If-None-Match") == etag {
		return reply(req, http.StatusNotModified, nil), nil
	}
	resp := reply(req, http.StatusOK, data)
	resp.Header.Set("ETag", etag)
	return resp, nil
}

func reply(req *http.Request, status int, data []byte) *http.Response {
	return &http.Response{Status: http.StatusText(status), StatusCode: status, Header: http.Header{}, Request: req,
		ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}
}

func (g *fakeGitHub) set(address string, data []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.files[address] = data
}

func (g *fakeGitHub) count(address string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, request := range g.requests {
		if request == address {
			n++
		}
	}
	return n
}

type world struct {
	*Client
	t        *testing.T
	github   *fakeGitHub
	sigstore *attesttest.Sigstore
	root     string
	game     bool // running
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, github: &fakeGitHub{t: t, files: map[string][]byte{}, answer: map[string]func(*http.Request) (*http.Response, error){}}, sigstore: attesttest.New(t, "sigstore")}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	w.root = root
	exetest.WriteClient(t, root, []byte("game 1"), "dwmapi.dll")
	w.restart(filepath.Join(t.TempDir(), "records"))
	return w
}

// restart makes a new client, as after a restart of the launcher.
func (w *world) restart(dir string) {
	c, err := New(Options{Dir: dir, HTTPClient: &http.Client{Transport: w.github}})
	must(w.t, err)
	c.trust.verifier = attest.NewVerifier(attest.Roots{Override: w.sigstore.Root()})
	c.running = func() (bool, error) { return w.game, nil }
	c.loaderReady = func(string) bool { return true }
	c.runtimeFiles = func(context.Context, string, string, string) (map[string][]byte, error) {
		return map[string][]byte{win64 + "dwmapi.dll": []byte("proxy"), win64 + "ue4ss/UE4SS.dll": []byte("ue4ss"), win64 + "ue4ss/LICENSE": []byte("MIT")}, nil
	}
	w.Client = c
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantKind(t *testing.T, err error, kind Kind) *Error {
	t.Helper()
	var typed *Error
	if !errors.As(err, &typed) || typed.Kind != kind {
		t.Fatalf("got %v, want kind %q", err, kind)
	}
	return typed
}

// pack is one mod of a release.
type pack struct {
	id, version string
	files       map[string]string // below the mod's folder
	needs       map[string]string
	sources     map[string]string
	noLoader    bool
	target      string
	exes        []string
	flagged     bool
	unscanned   bool
	// paths replaces the mapping of payload to the mod's folder.
	paths []manifest.ManagedPath
	// padding is zeros behind the package, which almost vanish in the envelope.
	padding int
}

func mod(id, version string) pack {
	return pack{id: id, version: version, files: map[string]string{"Scripts/main.lua": "print('" + version + "')", "enabled.lua": id}}
}

func zipped(t testing.TB, files map[string][]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		entry, err := writer.Create(name)
		must(t, err)
		_, err = entry.Write(files[name])
		must(t, err)
	}
	must(t, writer.Close())
	return out.Bytes()
}

// release builds the files of an attested release.
func (w *world) release(repository, tag string, packs []pack, claims ...func(*attesttest.Claims)) map[string][]byte {
	t := w.t
	t.Helper()
	version := strings.TrimPrefix(tag, "v")
	root := manifest.ReleaseRoot{Schema: 1, Release: version, Tag: tag, Repository: "https://github.com/" + repository, Commit: strings.Repeat("a", 40), Security: &manifest.ReleaseSecurity{}}
	files := make(map[string][]byte)
	for i, p := range packs {
		pkg := manifest.PackageManifest{
			Schema: "motortown/package/v1", ID: p.id, Version: p.version, Engine: manifest.Engine{Game: "MotorTown", ModLoader: "1.x"},
			TestedBuilds: []string{"0.7.21-B1194"}, TestedClientEXEs: p.exes, Dependencies: p.needs, DependencySources: p.sources, Targets: []string{manifest.Client},
			ManagedPaths: []manifest.ManagedPath{{Source: "payload", Target: "mtmod/packages/" + p.id, Strategy: "directory"}},
		}
		if p.paths != nil {
			pkg.ManagedPaths = p.paths
		}
		if p.noLoader {
			pkg.Engine.ModLoader = ""
		}
		if p.target != "" {
			pkg.Targets = []string{p.target}
		}
		if p.exes == nil && p.target != "dedicated" {
			sha, err := w.freshHash(w.root)
			must(t, err)
			pkg.TestedClientEXEs = []string{sha}
		}
		raw, err := manifest.CanonicalPackage(pkg)
		must(t, err)
		content := map[string][]byte{"mod.toml": raw}
		for name, data := range p.files {
			content["payload/"+name] = []byte(data)
		}
		archive := append(zipped(t, content), make([]byte, p.padding)...)
		asset := fmt.Sprintf("package-%d.zip", i)
		files[asset] = archive
		sha := digest(archive)
		root.Artifacts = append(root.Artifacts, manifest.ReleaseArtifact{
			PackageID: p.id, PackagePath: p.id, Asset: asset, Version: p.version, ArchiveSHA256: sha, ArchiveSize: int64(len(archive)),
			ManifestPath: "mod.toml", PackageManifestSHA256: digest(raw), PackageManifestSize: int64(len(raw)),
		})
		if p.unscanned {
			continue
		}
		report := vt.VTReport{State: vt.Clean, ArtifactSHA256: sha, ReportID: sha, ReportTimestamp: "2026-12-29T10:00:00Z", Engines: 70}
		if p.flagged {
			finding := security.Finding{Provider: "virustotal", ArtifactSHA256: sha, DetectorID: "Engine", Category: "malicious", Engine: "Engine", Result: "Trojan.X", ReportID: sha, ReportTimestamp: report.ReportTimestamp}
			report.State, report.Findings = vt.Findings, []security.Finding{finding}
			root.Security.Findings = append(root.Security.Findings, manifest.ReleaseFinding{ID: security.Fingerprint(finding), Provider: finding.Provider, Artifact: asset, ArtifactSHA256: sha, DetectorID: "Engine", Engine: "Engine", Category: finding.Category, Label: finding.Result, ReportID: sha, ObservedAt: finding.ReportTimestamp})
		}
		data, err := json.Marshal(map[string]any{"provider": "virustotal", "records": []any{map[string]any{"report": report}}})
		must(t, err)
		name := fmt.Sprintf("scan-%d.json", i)
		files[name] = data
		root.Security.ScanAttestations = append(root.Security.ScanAttestations, manifest.ScanAttestation{Provider: "virustotal", Mode: "advisory", ReportAsset: name, ReportSHA256: digest(data), ReportSize: int64(len(data)), CoversArtifacts: []string{asset}})
	}
	if len(root.Security.ScanAttestations) == 0 {
		root.Security = nil
	}
	payload, err := manifest.CanonicalRelease(root)
	must(t, err)
	files["release-manifest.json"] = payload
	files["release-manifest.sigstore.json"] = w.sigstore.AttestManifest(payload, claims...)
	return files
}

func (w *world) publish(repository, tag string, packs ...pack) {
	w.t.Helper()
	w.github.set(releaseURL(repository, tag), zipped(w.t, w.release(repository, tag, packs)))
}

func change(id, version string) Change {
	return Change{Repository: repo, Mod: id, Version: version, Tag: "v" + version}
}

func (w *world) planFor(change Change) *Plan {
	w.t.Helper()
	plan, err := w.Plan(w.t.Context(), w.root, change)
	must(w.t, err)
	return plan
}

func (w *world) apply(change Change, decisions Decisions) (*Result, error) {
	w.t.Helper()
	plan := w.planFor(change)
	result, err := w.Apply(w.t.Context(), plan, decisions, nil)
	if KindOf(err) == KindMorePackages {
		// The player agrees to the dependencies.
		var stopped *Error
		errors.As(err, &stopped)
		plan.Confirm(stopped.Blockers[0])
		result, err = w.Apply(w.t.Context(), plan, decisions, nil)
	}
	return result, err
}

func (w *world) install(id, version string) *Result {
	w.t.Helper()
	result, err := w.apply(change(id, version), Decisions{})
	must(w.t, err)
	return result
}

func (w *world) status() *Status {
	w.t.Helper()
	status, err := w.Status(w.t.Context(), w.root)
	must(w.t, err)
	return status
}

func (w *world) path(name string) string { return filepath.Join(w.root, filepath.FromSlash(name)) }

func (w *world) write(name, data string) {
	w.t.Helper()
	must(w.t, os.MkdirAll(filepath.Dir(w.path(name)), 0755))
	must(w.t, os.WriteFile(w.path(name), []byte(data), 0644))
}

func (w *world) read(name string) string {
	w.t.Helper()
	data, err := os.ReadFile(w.path(name))
	must(w.t, err)
	return string(data)
}

func (w *world) exists(name string) bool {
	_, err := os.Lstat(w.path(name))
	return err == nil
}

// snapshot is every file of the game folder outside .mtpm.
func (w *world) snapshot() map[string]string {
	w.t.Helper()
	files := make(map[string]string)
	must(w.t, filepath.WalkDir(w.root, func(name string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".mtpm" {
				return filepath.SkipDir
			}
			return nil
		}
		relative, _ := filepath.Rel(w.root, name)
		data, err := os.ReadFile(name)
		files[filepath.ToSlash(relative)] = string(data)
		return err
	}))
	return files
}

func modFile(id, name string) string { return "mtmod/packages/" + id + "/" + name }
