package commands

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

const fixtureRepo = "https://github.com/publisher/repository"
const fixtureID = "publisher.demo"

type fixtureAsset struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// fixtureRelease has one asset on GitHub, the envelope. Files are what it
// contains, so that a test can change each of them.
type fixtureRelease struct {
	Tag   string
	Files []fixtureAsset
}

func (r fixtureRelease) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"tag_name": r.Tag, "assets": []fixtureAsset{{r.id(), github.EnvelopeName}}})
}

// id is the asset ID of the envelope: that of its first file.
func (r fixtureRelease) id() int { return r.Files[0].ID }

type fixtureRegistry struct {
	mu        sync.Mutex
	assets    map[int][]byte
	downloads map[int]int
	releases  []fixtureRelease
	sigstore  *attesttest.Sigstore
}

func (r *fixtureRegistry) envelope(out io.Writer, release fixtureRelease) {
	r.downloads[release.id()]++
	writer := zip.NewWriter(out)
	defer writer.Close()
	for _, file := range release.Files {
		if data, exists := r.assets[file.ID]; exists {
			entry, _ := writer.Create(file.Name)
			entry.Write(data)
		}
	}
}

func (r *fixtureRegistry) ServeHTTP(out http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	path := strings.TrimPrefix(req.URL.Path, "/repos/publisher/repository/releases")
	if id, err := strconv.Atoi(strings.TrimPrefix(path, "/assets/")); err == nil {
		for _, release := range r.releases {
			if release.id() == id {
				r.envelope(out, release)
				return
			}
		}
	}
	if file, ok := strings.CutPrefix(req.URL.Path, "/publisher/repository/releases/download/"); ok {
		for _, release := range r.releases {
			if file == release.Tag+"/"+github.EnvelopeName {
				r.envelope(out, release)
				return
			}
		}
	}
	if strings.HasPrefix(req.URL.Path, "/repos/publisher/repository/commits/") {
		fmt.Fprintf(out, `{"sha":%q}`, strings.Repeat("a", 40))
		return
	}
	for _, release := range r.releases {
		if path == "/tags/"+release.Tag {
			json.NewEncoder(out).Encode(release)
			return
		}
	}
	if path == "" {
		json.NewEncoder(out).Encode(r.releases)
		return
	}
	http.NotFound(out, req)
}

func newFixture(t *testing.T) (Service, *fixtureRegistry, string) {
	t.Helper()
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "")
	registry := &fixtureRegistry{sigstore: attesttest.New(t, "sigstore"), assets: map[int][]byte{}, downloads: map[int]int{}}
	for i, version := range []string{"1.0.0", "1.1.0"} {
		pkg := manifest.PackageManifest{
			Schema: "motortown/package/v1", ID: fixtureID, Version: version,
			Engine:       manifest.Engine{Game: "MotorTown"},
			Features:     map[string]manifest.Feature{"startup": {Type: "boolean", RequiresRestart: true}},
			ManagedPaths: []manifest.ManagedPath{{Source: "payload", Target: "mods/demo", Strategy: "directory"}},
		}
		data, err := manifest.CanonicalPackage(pkg)
		if err != nil {
			t.Fatal(err)
		}
		var artifact bytes.Buffer
		writer := zip.NewWriter(&artifact)
		for _, file := range []struct{ name, content string }{{"mod.toml", string(data)}, {"payload/mod.dll", version}} {
			entry, err := writer.Create(file.name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(entry, file.content); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		tag := "federation-v" + version
		root := manifest.ReleaseRoot{
			Schema: 1, Release: version, Tag: tag, Repository: fixtureRepo, Commit: strings.Repeat("a", 40),
			Artifacts: []manifest.ReleaseArtifact{{
				PackageID: fixtureID, PackagePath: "runtime", Asset: "demo.zip", Version: version,
				ArchiveSHA256: hash(artifact.Bytes()), ArchiveSize: int64(artifact.Len()), ManifestPath: "mod.toml",
				PackageManifestSHA256: hash(data), PackageManifestSize: int64(len(data)),
			}},
		}
		if i == 1 {
			root.Security = &manifest.ReleaseSecurity{Findings: []manifest.ReleaseFinding{{
				ID: strings.Repeat("a", 64), Provider: "virustotal", Artifact: "demo.zip",
				ArtifactSHA256: root.Artifacts[0].ArchiveSHA256, DetectorID: "detector", Category: "suspicious",
				Engine: "Engine", Label: "example result", ReportID: "report", ObservedAt: "2026-01-01T00:00:00Z",
			}}}
		}
		rootBytes, err := manifest.CanonicalRelease(root)
		if err != nil {
			t.Fatal(err)
		}
		assets := []fixtureAsset{{i*3 + 1, "release-manifest.json"}, {i*3 + 2, "release-manifest.sigstore.json"}, {i*3 + 3, "demo.zip"}}
		for j, data := range [][]byte{rootBytes, registry.sigstore.AttestManifest(rootBytes), artifact.Bytes()} {
			registry.assets[assets[j].ID] = data
		}
		registry.releases = append(registry.releases, fixtureRelease{tag, assets})
	}
	server := httptest.NewServer(registry)
	t.Cleanup(server.Close)
	trust := attest.NewVerifier(attest.Roots{Override: registry.sigstore.Root()})
	svc := Service{Allow: []string{NoScan}, Trust: trust, Source: &github.Client{
		APIBaseURL: server.URL, HTTPClient: server.Client(), Trust: trust,
	}}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(dir, "server.toml")
	if err := Init(project, manifest.Dedicated); err != nil {
		t.Fatal(err)
	}
	return svc, registry, project
}

func TestLifecycleRollbackConsentAndCleanup(t *testing.T) {
	svc, registry, project := newFixture(t)
	ctx := context.Background()
	root := filepath.Dir(project)
	lock := filepath.Join(root, "server.lock")
	target := filepath.Join(root, "mods", "demo", "mod.dll")
	ownership := filepath.Join(root, ".mtpm", "ownership.json")
	source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}
	if err := svc.Add(ctx, project, source, Overrides{}); err != nil {
		t.Fatal(err)
	}
	oldLock := mustRead(t, lock)
	if got := string(mustRead(t, target)); got != "1.0.0" {
		t.Fatalf("installed %q", got)
	}
	notices, err := svc.UpdateCheck(ctx, project)
	if err != nil || len(notices) != 1 || notices[0].Latest != "1.1.0" {
		t.Fatalf("notices=%v error=%v", notices, err)
	}
	before := mustRead(t, project)
	if err := svc.UpdateTo(ctx, project, fixtureID, "1.1.0"); err == nil || !strings.Contains(err.Error(), "--allow ") {
		t.Fatalf("update without consent: %v", err)
	}
	if !bytes.Equal(before, mustRead(t, project)) || !bytes.Equal(oldLock, mustRead(t, lock)) {
		t.Fatal("failed update edited metadata")
	}
	svc.Allow = allowValues(svc.UpdateTo(ctx, project, fixtureID, "1.1.0"))
	if err := svc.UpdateTo(ctx, project, fixtureID, "1.1.0"); err != nil {
		t.Fatal(err)
	}
	updated := mustRead(t, project)
	newLock, err := lockfile.Decode(mustRead(t, lock))
	if err != nil || len(newLock.Packages[0].AcknowledgedFindings) != 1 {
		t.Fatalf("updated lock: %#v %v", newLock, err)
	}
	if err := os.WriteFile(lock, oldLock, 0600); err != nil {
		t.Fatal(err)
	}
	// A rollback restores the profile together with its lock.
	if err := svc.Install(ctx, project, true); err == nil || !strings.Contains(err.Error(), "profile and lock disagree") {
		t.Fatalf("locked install ignored the profile: %v", err)
	}
	if err := os.WriteFile(project, before, 0600); err != nil {
		t.Fatal(err)
	}
	updated = before
	if err := svc.Install(ctx, project, true); err != nil {
		t.Fatal(err)
	}
	if string(mustRead(t, target)) != "1.0.0" || !bytes.Equal(updated, mustRead(t, project)) || !bytes.Equal(oldLock, mustRead(t, lock)) {
		t.Fatal("locked replay changed pins or desired file")
	}
	registry.mu.Lock()
	downloads := registry.downloads[1]
	registry.mu.Unlock()
	if downloads < 2 {
		t.Fatalf("locked replay did not re-download old bytes: requests=%d", downloads)
	}
	if err := svc.Prune(ctx, project, true); err == nil {
		t.Fatal("pruned installed profile")
	}
	if err := os.WriteFile(target, []byte("operator edits"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := svc.Doctor(project); err == nil {
		t.Fatal("doctor did not detect modified file")
	}
	if err := svc.Uninstall(ctx, project); err != nil {
		t.Fatal(err)
	}
	if got := string(mustRead(t, target)); got != "operator edits" {
		t.Fatalf("lost modified file: %q", got)
	}
	mustRead(t, project)
	mustRead(t, lock)
	mustRead(t, ownership)
	if err := svc.Prune(ctx, project, false); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{lock, ownership} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("prune %s: %v", path, err)
		}
	}
	mustRead(t, project)
	if err := svc.Prune(ctx, project, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(project); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("profile prune: %v", err)
	}
}

func TestAddFailuresKeepProfile(t *testing.T) {
	for _, test := range []struct {
		name   string
		config Overrides
		change func(*fixtureRegistry, string) error
	}{
		{name: "failed download", change: func(r *fixtureRegistry, _ string) error { delete(r.assets, 3); return nil }},
		{name: "failed attestation", change: func(r *fixtureRegistry, _ string) error { r.assets[2][100] ^= 1; return nil }},
		{name: "failed config validation", config: Overrides{Config: map[string]any{"invalid": true}}},
		{name: "failed target installation", change: func(_ *fixtureRegistry, root string) error {
			return os.MkdirAll(filepath.Join(root, "mods", "demo"), 0700)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, registry, project := newFixture(t)
			before := mustRead(t, project)
			if test.change != nil {
				registry.mu.Lock()
				err := test.change(registry, filepath.Dir(project))
				registry.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			}
			source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}
			if err := svc.Add(context.Background(), project, source, test.config); err == nil {
				t.Fatal("expected add failure")
			}
			if !bytes.Equal(before, mustRead(t, project)) {
				t.Fatal("failed add edited desired file")
			}
			for _, name := range []string{"server.lock", filepath.Join(".mtpm", "ownership.json")} {
				if _, err := os.Stat(filepath.Join(filepath.Dir(project), name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("created %s: %v", name, err)
				}
			}
		})
	}
}

// allowValues returns what a refusal asks the operator to pass to --allow.
func allowValues(err error) []string {
	var values []string
	if err != nil {
		for _, match := range regexp.MustCompile(`--allow (\S+)`).FindAllStringSubmatch(err.Error(), -1) {
			values = append(values, match[1])
		}
	}
	return values
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestNewerPublishedFindingRequiresConsentWithOlderDirectCleanReport(t *testing.T) {
	svc, _, project := newFixture(t)
	var when = time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC).Unix()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sha := strings.TrimPrefix(r.URL.Path, "/api/v3/files/")
		fmt.Fprintf(w, `{"data":{"id":%q,"attributes":{"sha256":%q,"last_analysis_date":%d,"last_analysis_stats":{"undetected":1},"last_analysis_results":{"detector":{"engine_name":"Engine","category":"undetected"}}}}}`, sha, sha, when)
	}))
	defer server.Close()
	svc.VT = &vt.Client{BaseURL: server.URL}
	svc.VTKey = []byte("fixture-key")
	source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.1.0"}
	if err := svc.Add(context.Background(), project, source, Overrides{}); err == nil || !strings.Contains(err.Error(), "--allow ") {
		t.Fatalf("older direct clean report displaced published finding: %v", err)
	}
	svc.Allow = allowValues(svc.Add(context.Background(), project, source, Overrides{}))
	if err := svc.Add(context.Background(), project, source, Overrides{}); err != nil {
		t.Fatal(err)
	}
	pin, err := lockfile.Decode(mustRead(t, filepath.Join(filepath.Dir(project), "server.lock")))
	if err != nil || len(pin.Packages) != 1 || len(pin.Packages[0].AcknowledgedFindings) != 1 {
		t.Fatalf("lock=%+v, error=%v", pin, err)
	}
}

func TestRestartReportsRealPackageAndFeatureTransitions(t *testing.T) {
	svc, _, project := newFixture(t)
	var output bytes.Buffer
	svc.Output = &output
	ctx := context.Background()
	check := func(action string, err error, want string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if want == "" && strings.Contains(output.String(), "Restart required") ||
			want != "" && (!strings.Contains(output.String(), "Restart required") || !strings.Contains(output.String(), want)) {
			t.Fatalf("%s output %q, restart reason %q", action, output.String(), want)
		}
		output.Reset()
	}

	source := resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: "1.0.0"}
	check("enabled startup feature on install", svc.Add(ctx, project, source, Overrides{Features: map[string]bool{"startup": true}}), fixtureID+".startup")
	check("locked replay with enabled startup feature", svc.Install(ctx, project, true), "")
	check("unlocked replay with enabled startup feature", svc.Install(ctx, project, false), "")

	desired, err := manifest.ParseProject(mustRead(t, project))
	if err != nil {
		t.Fatal(err)
	}
	desired.Dependencies[fixtureID].Features["startup"] = false
	bytes, err := toml.Marshal(desired)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(project, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	check("disabled last startup feature", svc.Install(ctx, project, false), fixtureID+".startup")
	check("replay with disabled startup feature", svc.Install(ctx, project, true), "")
	svc.Allow = allowValues(svc.UpdateTo(ctx, project, fixtureID, "1.1.0"))
	output.Reset()
	check("updated package files", svc.UpdateTo(ctx, project, fixtureID, "1.1.0"), "package files changed")
	check("removed package files", svc.Remove(ctx, project, fixtureID), "package files changed")
}
