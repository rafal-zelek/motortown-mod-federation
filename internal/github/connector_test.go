package github

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

const fixtureRepository = "https://github.com/acme/game-mod"

func TestResolveAttestedRelease(t *testing.T) {
	f := newFixture(t)
	f.attest("1.2.3", "federation-v1.2.3", true, "dedicated-prod", "memory-bridge")
	f.releases["v2.0.0"] = release{Tag: "v2.0.0", Assets: []asset{{99999, manifestAsset}}}
	client := f.client()
	for _, name := range []string{"dedicated-prod", "memory-bridge"} {
		source := resolver.SourceSelector{RepositoryURL: fixtureRepository, PackagePath: name, Selector: "1.2.3"}
		resolved, err := client.Resolve(t.Context(), source, manifest.Target{})
		if err != nil {
			t.Fatal(err)
		}
		if resolved.Root.Tag != "federation-v1.2.3" || resolved.Package.ID != name {
			t.Fatalf("unexpected resolution: %+v", resolved)
		}
		filename := resolved.ArchivePath
		if err := resolved.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filename); !os.IsNotExist(err) {
			t.Fatalf("verified archive still exists after cleanup: %v", err)
		}
	}
	source := resolver.SourceSelector{RepositoryURL: fixtureRepository, Selector: "1.2.3"}
	if _, err := client.Resolve(t.Context(), source, manifest.Target{}); !errors.Is(err, resolver.ErrAmbiguousPackage) {
		t.Fatalf("expected ambiguity, got %v", err)
	}
	source.PackagePath, source.Selector = "dedicated-prod", resolver.Latest
	latest, err := client.Resolve(t.Context(), source, manifest.Target{})
	if err != nil {
		t.Fatal(err)
	}
	latest.Close()

	if want := (attest.Signer{Repository: fixtureRepository, RepositoryID: attesttest.RepositoryID,
		WorkflowRef: "rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml@refs/tags/v1.2.3",
		WorkflowSHA: "0123456789abcdef0123456789abcdef01234567"}); latest.Signer != want {
		t.Fatalf("signer %+v, want %+v", latest.Signer, want)
	}
}

// Whatever is wrong with an attestation, no way to read the release accepts it.
func TestUntrustedReleaseIsRejected(t *testing.T) {
	const tag = "federation-v1.2.3"
	attested := func(change func(*attesttest.Claims)) func(*fixture) {
		return func(f *fixture) {
			var payload []byte
			f.change(tag, manifestAsset, func(data []byte) []byte { payload = data; return data })
			f.change(tag, fedrelease.AttestationName, func([]byte) []byte { return f.sigstore.AttestManifest(payload, change) })
		}
	}
	for _, test := range []struct {
		name, want string
		change     func(*fixture)
	}{
		{"no attestation", "no GitHub attestation", func(f *fixture) { f.change(tag, fedrelease.AttestationName, drop) }},
		{"broken attestation", "attestation", func(f *fixture) { f.change(tag, fedrelease.AttestationName, flip) }},
		{"changed package", "does not match the size or SHA-256", func(f *fixture) { f.change(tag, "memory-bridge.zip", flip) }},
		{"changed manifest", "does not cover the file", func(f *fixture) {
			f.change(tag, manifestAsset, func(data []byte) []byte {
				return bytes.Replace(data, []byte(strings.Repeat("a", 40)), []byte(strings.Repeat("b", 40)), 1)
			})
		}},
		{"another repository", `belongs to the repository "https://github.com/evil/mod"`, attested(func(c *attesttest.Claims) { c.Repository = "https://github.com/evil/mod" })},
		{"workflow called by branch", "only a release tag of Federation", attested(func(c *attesttest.Claims) { c.Workflow = attesttest.Workflow + "@refs/heads/main" })},
		{"package not attested", "does not cover the file", attested(func(c *attesttest.Claims) { c.Subjects = c.Subjects[:1] })},
		{"another Sigstore", "unknown to the trusted root", func(f *fixture) {
			f.sigstore = attesttest.New(f.t, "other")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			f.attest("1.2.3", tag, true, "memory-bridge")
			test.change(f)
			client := f.client()
			for name, resolve := range map[string]func() (*Resolved, error){
				"exact": func() (*Resolved, error) { return client.Resolve(t.Context(), bridge("1.2.3"), manifest.Target{}) },
				"latest": func() (*Resolved, error) {
					return client.Resolve(t.Context(), bridge(resolver.Latest), manifest.Target{})
				},
				"tag": func() (*Resolved, error) { return client.ResolveTag(t.Context(), bridge("1.2.3"), tag) },
				"locked": func() (*Resolved, error) {
					return client.ResolveLocked(t.Context(), bridge("1.2.3"), manifest.LockedPackage{Release: tag})
				},
			} {
				if _, err := resolve(); err == nil || !strings.Contains(err.Error(), test.want) {
					t.Errorf("%s: want %q, got %v", name, test.want, err)
				}
			}
		})
	}
}

func TestLatestBareRepositoryChecksSelectedRelease(t *testing.T) {
	f := newFixture(t)
	f.attest("1.2.3", "federation-v1.2.3", false, "dedicated-prod", "memory-bridge")
	f.attest("1.3.0", "federation-v1.3.0", false, "dedicated-prod")
	client := f.client()
	source := resolver.SourceSelector{RepositoryURL: fixtureRepository, Selector: resolver.Latest}
	resolved, err := client.Resolve(t.Context(), source, manifest.Target{})
	if err != nil {
		t.Fatal(err)
	}
	defer resolved.Close()
	if resolved.Root.Release != "1.3.0" {
		t.Fatalf("selected release %s, expected 1.3.0", resolved.Root.Release)
	}
}

func TestLatestCompatibleAndFederationFailure(t *testing.T) {
	f := newFixture(t)
	f.attest("2.0.0", "federation-v2.0.0", false, "memory-bridge")
	f.attest("1.2.3", "federation-v1.2.3", true, "memory-bridge")
	client := f.client()
	source := resolver.SourceSelector{RepositoryURL: fixtureRepository, PackagePath: "memory-bridge", Selector: resolver.LatestCompatible}
	result, err := client.Resolve(t.Context(), source, manifest.Target{Game: "motortown", GameBuild: "0.7.12-B100"})
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close()
	if result.Package.Version != "1.2.3" {
		t.Fatalf("resolved version %s, expected older tested version", result.Package.Version)
	}

	f.releases["federation-v3.0.0"] = release{Tag: "federation-v3.0.0", Assets: []asset{{99999, EnvelopeName}}}
	for _, selector := range []string{"2.5.0", resolver.Latest, resolver.LatestCompatible} {
		source.Selector = selector
		if _, err := client.Resolve(t.Context(), source, manifest.Target{}); err == nil || errors.Is(err, resolver.ErrPackageNotFound) {
			t.Fatalf("%s beside an unreadable federation release: %v", selector, err)
		}
	}
}

func TestEmptyFederationReleaseIsIgnored(t *testing.T) {
	f := newFixture(t)
	f.attestProduct("2.0.0", "1.0.0", "v2.0.0", true, "memory-bridge")
	// Placeholders under the package version tag and a newer product tag.
	for _, tag := range []string{"federation-v1.0.0", "federation-v3.0.0"} {
		f.releases[tag] = release{Tag: tag}
	}
	for _, selector := range []string{"1.0.0", resolver.Latest, resolver.LatestCompatible} {
		wantTag(t, f.client(), selector, "v2.0.0")
	}
	if _, err := f.client().ResolveTag(t.Context(), bridge("1.0.0"), "federation-v1.0.0"); err == nil {
		t.Fatal("pinned placeholder resolved")
	}
}

func TestAssetRedirectStripsPrivateCredential(t *testing.T) {
	f := newFixture(t)
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "test-token")
	f.attest("1.2.3", "v1.2.3", false, "memory-bridge")
	f.requireToken = true
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("authorization header leaked to asset host")
		}
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/"), 10, 64)
		_, _ = w.Write(f.files[id])
	}))
	t.Cleanup(target.Close)
	f.redirect = target.URL
	client := f.client()
	result, err := client.Resolve(t.Context(), resolver.SourceSelector{RepositoryURL: fixtureRepository, Selector: "1.2.3"}, manifest.Target{})
	if err != nil {
		t.Fatal(err)
	}
	result.Close()
}

type fixture struct {
	t            *testing.T
	sigstore     *attesttest.Sigstore
	releases     map[string]release
	files        map[int64][]byte
	requireToken bool
	redirect     string
	commit       string
	noAPI        bool     // fail the test on any REST API request
	requests     []string // paths in order
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "")
	return &fixture{t: t, sigstore: attesttest.New(t, "sigstore"), commit: strings.Repeat("a", 40),
		releases: map[string]release{}, files: map[int64][]byte{}}
}

func (f *fixture) attest(version, tag string, tested bool, packages ...string) {
	f.t.Helper()
	f.attestProduct(version, version, tag, tested, packages...)
}

// attestProduct publishes package version inside an independently versioned
// product release. Equal inputs give byte-identical package archives.
func (f *fixture) attestProduct(product, version, tag string, tested bool, packages ...string) {
	f.t.Helper()
	envelope := map[string][]byte{}
	root := manifest.ReleaseRoot{Schema: 1, Release: product, Repository: fixtureRepository, Tag: tag, Commit: strings.Repeat("a", 40)}
	for _, name := range packages {
		pkg := manifest.PackageManifest{Schema: "motortown/package/v1", ID: name, Version: version, Engine: manifest.Engine{Game: "motortown"},
			ManagedPaths: []manifest.ManagedPath{{Source: "contents", Target: name, Strategy: "directory"}}}
		if tested {
			pkg.TestedBuilds = []string{"0.7.12-B100"}
		}
		data, err := manifest.CanonicalPackage(pkg)
		if err != nil {
			f.t.Fatal(err)
		}
		archive := zipped(f.t, map[string][]byte{"meta/mod.toml": data})
		envelope[name+".zip"] = archive
		root.Artifacts = append(root.Artifacts, manifest.ReleaseArtifact{PackageID: name, Asset: name + ".zip", Version: version,
			ArchiveSize: int64(len(archive)), ArchiveSHA256: manifest.SHA256(archive), ManifestPath: "meta/mod.toml",
			PackageManifestSize: int64(len(data)), PackageManifestSHA256: manifest.SHA256(data)})
	}
	payload, err := manifest.CanonicalRelease(root)
	if err != nil {
		f.t.Fatal(err)
	}
	envelope[manifestAsset], envelope[fedrelease.AttestationName] = payload, f.sigstore.AttestManifest(payload)
	id := int64(len(f.files) + 1)
	f.files[id] = zipped(f.t, envelope)
	f.releases[tag] = release{Tag: tag, Assets: []asset{{ID: id, Name: EnvelopeName}}}
}

func zipped(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

// rewrite replaces one file inside a ZIP, or removes it if change returns nil.
func rewrite(t *testing.T, archive []byte, name string, change func([]byte) []byte) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, member := range reader.File {
		body, err := member.Open()
		if err != nil {
			t.Fatal(err)
		}
		if files[member.Name], err = io.ReadAll(body); err != nil {
			t.Fatal(err)
		}
	}
	if files[name] == nil {
		t.Fatalf("no %s in the archive", name)
	}
	if files[name] = change(files[name]); files[name] == nil {
		delete(files, name)
	}
	return zipped(t, files)
}

// change rewrites one file of a published envelope.
func (f *fixture) change(tag, name string, change func([]byte) []byte) {
	f.t.Helper()
	id := f.releases[tag].Assets[0].ID
	f.files[id] = rewrite(f.t, f.files[id], name, change)
}

func flip(data []byte) []byte { data[len(data)/2] ^= 0xff; return data }
func drop([]byte) []byte      { return nil }

func (f *fixture) trust() *attest.Verifier {
	return attest.NewVerifier(attest.Roots{Override: f.sigstore.Root()})
}

func (f *fixture) client() *Client {
	f.t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests = append(f.requests, r.URL.Path)
		if name, ok := strings.CutPrefix(r.URL.Path, "/acme/game-mod/releases/download/"); ok {
			if r.Header.Get("Authorization") != "" {
				f.t.Error("credential sent to the public download")
			}
			tag, name, _ := strings.Cut(name, "/")
			file, err := f.releases[tag].asset(name)
			if err != nil || f.requireToken {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(f.files[file.ID])
			return
		}
		if f.noAPI {
			f.t.Errorf("REST API request: %s", r.URL)
		}
		if f.requireToken && r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/repos/acme/game-mod")
		switch {
		case path == "/releases":
			list := make([]release, 0, len(f.releases))
			for _, release := range f.releases {
				list = append(list, release)
			}
			_ = json.NewEncoder(w).Encode(list)
		case strings.HasPrefix(path, "/commits/refs/tags/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": f.commit})
		case strings.HasPrefix(path, "/releases/tags/"):
			release, ok := f.releases[strings.TrimPrefix(path, "/releases/tags/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(release)
		case strings.HasPrefix(path, "/releases/assets/"):
			id, _ := strconv.ParseInt(strings.TrimPrefix(path, "/releases/assets/"), 10, 64)
			data, ok := f.files[id]
			if !ok || r.Header.Get("Accept") != "application/octet-stream" {
				http.NotFound(w, r)
				return
			}
			if f.redirect != "" {
				http.Redirect(w, r, fmt.Sprintf("%s/%d", f.redirect, id), http.StatusFound)
				return
			}
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	f.t.Cleanup(server.Close)
	return &Client{APIBaseURL: server.URL, Trust: f.trust()}
}
