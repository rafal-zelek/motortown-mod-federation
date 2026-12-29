package e2e

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

const repo = "https://github.com/rafal-zelek/motortown-mod-federation"

type published struct {
	Tag    string  `json:"tag_name"`
	Assets []asset `json:"assets"`
	commit string
}
type asset struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}
type fixture struct {
	mu       sync.Mutex
	releases []published
	assets   map[int][]byte
	sigstore *attesttest.Sigstore
	noAPI    func(string) // called for REST API requests when set
}

func (f *fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/repos/rafal-zelek/motortown-mod-federation/releases")
	if r.Header.Get("Authorization") != "" {
		http.Error(w, "unexpected credential", 400)
		return
	}
	if file, ok := strings.CutPrefix(r.URL.Path, "/rafal-zelek/motortown-mod-federation/releases/download/"); ok {
		for _, rel := range f.releases {
			for _, a := range rel.Assets {
				if file == rel.Tag+"/"+a.Name {
					w.Write(f.assets[a.ID])
					return
				}
			}
		}
		http.NotFound(w, r)
		return
	}
	if f.noAPI != nil {
		f.noAPI(r.URL.Path)
	}
	if strings.HasPrefix(p, "/assets/") {
		id, _ := strconv.Atoi(strings.TrimPrefix(p, "/assets/"))
		if b, ok := f.assets[id]; ok {
			w.Write(b)
			return
		}
	}
	if tag, ok := strings.CutPrefix(r.URL.Path, "/repos/rafal-zelek/motortown-mod-federation/commits/refs/tags/"); ok {
		for _, rel := range f.releases {
			if tag == rel.Tag {
				json.NewEncoder(w).Encode(map[string]string{"sha": rel.commit})
				return
			}
		}
	}
	if p == "" {
		json.NewEncoder(w).Encode(f.releases)
		return
	}
	for _, rel := range f.releases {
		if p == "/tags/"+rel.Tag {
			json.NewEncoder(w).Encode(rel)
			return
		}
	}
	http.NotFound(w, r)
}
func (f *fixture) publish(t *testing.T, dir string) manifest.ReleaseRoot {
	t.Helper()
	root, e := release.Inspect(dir)
	must(t, e)
	f.sigstore.AttestRelease(dir)
	entries, e := os.ReadDir(dir)
	must(t, e)
	var envelope bytes.Buffer
	z := zip.NewWriter(&envelope)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		w, e := z.Create(entry.Name())
		must(t, e)
		_, e = w.Write(read(t, filepath.Join(dir, entry.Name())))
		must(t, e)
	}
	must(t, z.Close())
	f.mu.Lock()
	defer f.mu.Unlock()
	id := len(f.assets) + 1
	f.assets[id] = envelope.Bytes()
	r := published{Tag: root.Tag, commit: root.Commit, Assets: []asset{{id, github.EnvelopeName}}}
	f.releases = append(f.releases, r)
	return root
}

type noCredentials struct{}

func (noCredentials) Get(string, string) ([]byte, error) { return nil, credentials.ErrNotFound }
func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func read(t *testing.T, p string) []byte     { t.Helper(); b, e := os.ReadFile(p); must(t, e); return b }
func write(t *testing.T, p string, b []byte) { t.Helper(); must(t, os.WriteFile(p, b, 0600)) }
func run(t *testing.T, dir, bin string, args ...string) string {
	t.Helper()
	c := exec.Command(bin, args...)
	c.Dir = dir
	b, e := c.CombinedOutput()
	if e != nil {
		t.Fatalf("%s %v: %v\n%s", bin, args, e, b)
	}
	return string(b)
}
func materialize(t *testing.T, root, helper, mtmod, version string, findings bool) string {
	t.Helper()
	dir := t.TempDir()
	run(t, root, helper, filepath.Join(root, "tests/e2e/testdata/inert-mod"), dir)
	path := filepath.Join(dir, "dist/package/mod.toml")
	pkg, e := manifest.ParsePackage(read(t, path))
	must(t, e)
	pkg.Version = version
	b, e := manifest.CanonicalPackage(pkg)
	must(t, e)
	write(t, path, b)
	write(t, filepath.Join(dir, "dist/package/payload/README.txt"), []byte(version))
	var spec map[string]any
	must(t, toml.Unmarshal(read(t, filepath.Join(dir, "creator-release.toml")), &spec))
	spec["release"].(map[string]any)["version"] = version
	spec["release"].(map[string]any)["tag"] = "federation-v" + version
	save := func() {
		b, e := toml.Marshal(spec)
		must(t, e)
		write(t, filepath.Join(dir, "creator-release.toml"), b)
	}
	save()
	if version == "1.0.0" {
		expectFailure := func(want string) {
			t.Helper()
			c := exec.Command(mtmod, "bundle", "./dist", "--file", "creator-release.toml")
			c.Dir = dir
			b, e := c.CombinedOutput()
			if e == nil || !strings.Contains(string(b), want) {
				t.Fatalf("bundle expected %s failure: %v %s", want, e, b)
			}
		}
		extra := filepath.Join(dir, "dist/undeclared.txt")
		write(t, extra, []byte("stray artifact"))
		expectFailure("undeclared")
		must(t, os.Remove(extra))
		packageDir := filepath.Join(dir, "dist/package")
		saved := filepath.Join(dir, "package-saved")
		must(t, os.Rename(packageDir, saved))
		expectFailure("")
		must(t, os.Rename(saved, packageDir))
	}
	run(t, dir, mtmod, "bundle", "./dist", "--file", "creator-release.toml")
	if findings {
		initial, e := release.Inspect(filepath.Join(dir, "release"))
		must(t, e)
		sha := initial.Artifacts[0].ArchiveSHA256
		f := security.Finding{Provider: "virustotal", ArtifactSHA256: sha, DetectorID: "fixture", Category: "suspicious", Engine: "FixtureEngine", EngineVersion: "1", Result: "Fixture.Detection", ReportID: sha, ReportTimestamp: "1970-01-01T00:00:01Z"}
		b, e := json.Marshal(security.Attestation{Provider: "virustotal", ArtifactSHA256: sha, Findings: []security.Finding{f}})
		must(t, e)
		write(t, filepath.Join(dir, "dist/scan.json"), b)
		spec["security"] = map[string]any{"scan_attestations": []any{map[string]any{"provider": "virustotal", "mode": "advisory", "report": "dist/scan.json", "covers_artifacts": []string{"example-inert-1.0.0.zip"}}}}
		save()
		must(t, os.RemoveAll(filepath.Join(dir, "release")))
		run(t, dir, mtmod, "bundle", "./dist", "--file", "creator-release.toml")
		// Build is noninteractive and does not gate on publisher detections.
		run(t, dir, mtmod, "release", "build", "--file", "creator-release.toml", "--output", "again")
		again, e := release.Inspect(filepath.Join(dir, "again"))
		must(t, e)
		if len(again.Security.Findings) != 1 {
			t.Fatal("build lost publisher detection")
		}
	}
	run(t, dir, mtmod, "release", "verify", "--directory", "release")
	return filepath.Join(dir, "release")
}
func TestActualPublisherOutputsThroughOperatorLifecycle(t *testing.T) {
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "")
	t.Setenv("MOTORTOWN_VT_API_KEY", "")
	root, e := filepath.Abs("../..")
	must(t, e)
	bin := t.TempDir()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	mtmod := filepath.Join(bin, "mtmod"+suffix)
	helper := filepath.Join(bin, "prepare"+suffix)
	run(t, root, "go", "build", "-o", mtmod, "./cmd/mtmod")
	run(t, root, "go", "build", "-o", helper, "./tests/e2e/testdata/inert-mod/prepare.go")
	first := materialize(t, root, helper, mtmod, "1.0.0", false)
	second := materialize(t, root, helper, mtmod, "1.1.0", true)
	sigstore := attesttest.New(t, "sigstore")
	reg := &fixture{sigstore: sigstore, assets: map[int][]byte{}}
	root1 := reg.publish(t, first)
	server := httptest.NewServer(reg)
	defer server.Close()
	trust := attest.NewVerifier(attest.Roots{Override: sigstore.Root()})
	source := &github.Client{APIBaseURL: server.URL, HTTPClient: server.Client(), Trust: trust, Credentials: noCredentials{}}
	var output bytes.Buffer
	svc := commands.Service{Source: source, Trust: trust, Output: &output, Allow: []string{commands.NoScan}}
	ctx := context.Background()
	profile := func(independent bool) string {
		d, e := filepath.EvalSymlinks(t.TempDir())
		must(t, e)
		p := filepath.Join(d, "motortown.toml")
		must(t, commands.Init(p, "dedicated"))
		if independent {
			v, e := manifest.ParseProject(read(t, p))
			must(t, e)
			v.Security.RequireIndependent = true
			b, e := toml.Marshal(v)
			must(t, e)
			write(t, p, b)
		}
		return p
	}
	selector, e := resolver.ParseSourceURL(repo + "/fixtures/inert-mod@latest")
	must(t, e)
	project := profile(false)
	must(t, svc.Add(ctx, project, selector, commands.Overrides{Features: map[string]bool{"verbose": true}, Config: map[string]any{"message": "Operator", "interval_seconds": int64(60)}}))
	if want := "Attested by GitHub: built by github.com/rafal-zelek/motortown-mod-federation, released through Mod Federation v1.2.3\n"; strings.Count(output.String(), want) != 1 {
		t.Fatalf("output %q", output.String())
	}
	target := filepath.Join(filepath.Dir(project), "mtpm-example/README.txt")
	if string(read(t, target)) != "1.0.0" {
		t.Fatal("installed bytes differ")
	}
	settings := read(t, filepath.Join(filepath.Dir(project), "mtpm-example-settings.json"))
	if !bytes.Contains(settings, []byte("Operator")) || !bytes.Contains(settings, []byte("true")) {
		t.Fatalf("rendered config %s", settings)
	}
	lockPath := strings.TrimSuffix(project, ".toml") + ".lock"
	lock, e := lockfile.Decode(read(t, lockPath))
	must(t, e)
	pin := lock.Packages[0]
	if pin.Version != "1.0.0" || pin.SHA256 != root1.Artifacts[0].ArchiveSHA256 || pin.ReleaseManifestSHA256 == "" || pin.CompatibilityContractSHA256 == "" || pin.SourceRepositoryID != attesttest.RepositoryID || pin.SignerWorkflow == "" || pin.SignerDigest == "" {
		t.Fatalf("incomplete pins %#v", pin)
	}
	t.Run("locked install on a new server without the API", func(t *testing.T) {
		p := profile(false)
		write(t, p, read(t, project))
		write(t, strings.TrimSuffix(p, ".toml")+".lock", read(t, lockPath))
		reg.mu.Lock()
		reg.noAPI = func(path string) { t.Errorf("REST API request: %s", path) }
		reg.mu.Unlock()
		defer func() { reg.mu.Lock(); reg.noAPI = nil; reg.mu.Unlock() }()
		must(t, svc.Install(ctx, p, true))
		if string(read(t, filepath.Join(filepath.Dir(p), "mtpm-example/README.txt"))) != "1.0.0" {
			t.Fatal("installed bytes differ")
		}
	})
	t.Run("strict and default compatibility policy", func(t *testing.T) {
		strict := svc
		strict.Strict = true
		p := profile(false)
		original := read(t, p)
		if e := strict.Add(ctx, p, selector, commands.Overrides{}); e == nil || !strings.Contains(e.Error(), "compatibility unknown") {
			t.Fatalf("strict unknown compatibility: %v", e)
		}
		if !bytes.Equal(original, read(t, p)) {
			t.Fatal("strict rejection edited desired state")
		}
		normal := svc
		normal.Strict = false
		must(t, normal.Add(ctx, p, selector, commands.Overrides{}))
	})
	root2 := reg.publish(t, second)
	before := read(t, project)
	oldLock := read(t, lockPath)
	refused := svc.UpdateTo(ctx, project, "example.inert", "1.1.0")
	if refused == nil || !strings.Contains(refused.Error(), "FixtureEngine: Fixture.Detection (suspicious)") {
		t.Fatalf("publisher finding bypassed operator consent: %v", refused)
	}
	if !bytes.Equal(before, read(t, project)) || !bytes.Equal(oldLock, read(t, lockPath)) {
		t.Fatal("failed consent changed metadata")
	}
	_, fingerprint, _ := strings.Cut(refused.Error(), "--allow ")
	svc.Allow = []string{fingerprint}
	must(t, svc.UpdateTo(ctx, project, "example.inert", "1.1.0"))
	if string(read(t, target)) != "1.1.0" || !strings.Contains(output.String(), "VirusTotal: 1 engine flags this package (scanned 1970-01-01) https://") {
		t.Fatal("update did not display and consent to exact finding")
	}
	lock, e = lockfile.Decode(read(t, lockPath))
	must(t, e)
	if len(lock.Packages[0].AcknowledgedFindings) != 1 {
		t.Fatal("consent not pinned")
	}
	write(t, target, []byte("operator changed"))
	if e := svc.UpdateTo(ctx, project, "example.inert", "1.0.0"); e == nil {
		t.Fatal("update overwrote changed file")
	}
	must(t, svc.Uninstall(ctx, project))
	if string(read(t, target)) != "operator changed" {
		t.Fatal("uninstall removed changed file")
	}
	t.Run("required independent report", func(t *testing.T) {
		p := profile(true)
		if e := svc.Add(ctx, p, selector, commands.Overrides{}); e == nil {
			t.Fatal("missing independent report accepted")
		}
		vtServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("x-apikey") != "fixture-key" {
				t.Error("fixture credential absent")
			}
			sha := root2.Artifacts[0].ArchiveSHA256
			fmt.Fprintf(w, `{"data":{"id":%q,"attributes":{"sha256":%q,"last_analysis_date":1,"last_analysis_stats":{"undetected":1},"last_analysis_results":{"E":{"engine_name":"E","category":"undetected"}}}}}`, sha, sha)
		}))
		defer vtServer.Close()
		direct := svc
		direct.VT = &vt.Client{BaseURL: vtServer.URL, HTTPClient: vtServer.Client()}
		direct.VTKey = credentials.Secret("fixture-key")
		must(t, direct.Add(ctx, p, selector, commands.Overrides{}))
		if !strings.Contains(output.String(), "VirusTotal: 1 of 1 engines flags this package (scanned 1970-01-01)") {
			t.Fatal("missing direct comparison")
		}
	})
	t.Run("mutable asset rejected", func(t *testing.T) {
		reg.mu.Lock()
		for _, rel := range reg.releases {
			if rel.Tag == root1.Tag {
				// Any changed byte breaks a digest, a signature or a ZIP checksum.
				data := reg.assets[rel.Assets[0].ID]
				data[len(data)/2] ^= 1
			}
		}
		reg.mu.Unlock()
		p := profile(false)
		before := read(t, p)
		exact := selector
		exact.Selector = "1.0.0"
		if e := svc.Add(ctx, p, exact, commands.Overrides{}); e == nil {
			t.Fatal("changed release accepted")
		}
		if !bytes.Equal(before, read(t, p)) {
			t.Fatal("failed integrity check changed desired profile")
		}
		if _, e := os.Stat(strings.TrimSuffix(p, ".toml") + ".lock"); !os.IsNotExist(e) {
			t.Fatal("failed integrity check created lock")
		}
	})
}

type memoryStore struct {
	value []byte
	gets  int
}

func (s *memoryStore) Get(string, string) ([]byte, error) {
	s.gets++
	if len(s.value) == 0 {
		return nil, credentials.ErrNotFound
	}
	return s.value, nil
}
func (s *memoryStore) Set(_, _ string, b []byte) error {
	s.value = append([]byte(nil), b...)
	return nil
}
func (s *memoryStore) Delete(string, string) error { s.value = nil; return nil }
func (*memoryStore) Backend() string               { return "fixture-platform-store" }
func TestCredentialSourcesWithoutReadingHostStore(t *testing.T) {
	store := &memoryStore{}
	for _, tc := range []struct {
		name, env string
		stored    []byte
		source    credentials.Source
		want      bool
	}{{"none", "", nil, credentials.SourceNone, false}, {"platform", "", []byte("fixture-store"), credentials.SourceStore, true}, {"environment", "fixture-env", []byte("fixture-store"), credentials.SourceEnvironment, true}} {
		t.Run(tc.name, func(t *testing.T) {
			store.value = tc.stored
			store.gets = 0
			secret, source, e := credentials.ResolveWith(store, func(string) string { return tc.env }, credentials.ServiceVT, "default")
			must(t, e)
			if source != tc.source || (len(secret) > 0) != tc.want {
				t.Fatal("wrong source")
			}
			if tc.env != "" && store.gets != 0 {
				t.Fatal("read store despite environment precedence")
			}
		})
	}
}

// A tested game build cannot override a known loader or platform mismatch.
func TestTestedBuildDoesNotOverrideLoaderOrPlatformConstraints(t *testing.T) {
	pkg := manifest.PackageManifest{Schema: "motortown/package/v1", ID: "example.constraints", Version: "1.0.0", Engine: manifest.Engine{Game: "MotorTown", Loader: "ue4ss", LoaderVersion: "4.0.0", Platforms: []string{"windows-x86_64"}}, TestedBuilds: []string{"0.7.21-B1194"}}
	base := manifest.Target{Game: "MotorTown", GameBuild: "0.7.21-B1194", Loader: "ue4ss", LoaderVersion: "4.0.0", Platform: "windows-x86_64"}
	for _, tc := range []struct {
		name   string
		change func(*manifest.Target)
	}{
		{"loader", func(v *manifest.Target) { v.Loader = "other" }},
		{"loader version", func(v *manifest.Target) { v.LoaderVersion = "3.0.0" }},
		{"platform", func(v *manifest.Target) { v.Platform = "linux-x86_64" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := base
			tc.change(&target)
			r := compatibility.Evaluate(pkg, target)
			if r.Status != compatibility.Incompatible || r.Check(false) != nil || r.Check(true) == nil || r.EligibleForLatestCompatible() {
				t.Fatalf("mismatch policy %+v", r)
			}
		})
	}
}
