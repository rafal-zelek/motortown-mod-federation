package github

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

const fixtureRepository = "https://github.com/acme/game-mod"

func TestResolveSignedReleaseAndRejectChangedZIP(t *testing.T) {
	f := newFixture(t)
	f.sign("1.2.3", "federation-v1.2.3", true, "dedicated-prod", "memory-bridge")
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

	r := f.releases["federation-v1.2.3"]
	dedicated, err := r.asset("dedicated-prod.zip")
	if err != nil {
		t.Fatal(err)
	}
	f.files[dedicated.ID][10] ^= 0xff
	source.Selector = "1.2.3"
	if _, err := client.ResolveTag(t.Context(), source, r.Tag); err == nil || !strings.Contains(err.Error(), "signed size or SHA-256") {
		t.Fatalf("expected rejection before ZIP parsing, got %v", err)
	}
}

func TestLatestBareRepositoryChecksSelectedRelease(t *testing.T) {
	f := newFixture(t)
	f.sign("1.2.3", "federation-v1.2.3", false, "dedicated-prod", "memory-bridge")
	f.sign("1.3.0", "federation-v1.3.0", false, "dedicated-prod")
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
	f.sign("2.0.0", "federation-v2.0.0", false, "memory-bridge")
	f.sign("1.2.3", "federation-v1.2.3", true, "memory-bridge")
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

	f.releases["federation-v3.0.0"] = release{Tag: "federation-v3.0.0"}
	if _, err := client.Resolve(t.Context(), source, manifest.Target{}); err == nil {
		t.Fatal("expected failure on malformed federation release")
	}
}

func TestAssetRedirectStripsPrivateCredential(t *testing.T) {
	f := newFixture(t)
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "test-token")
	f.sign("1.2.3", "v1.2.3", false, "memory-bridge")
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
	keyring      *signing.Keyring
	private      ed25519.PrivateKey
	releases     map[string]release
	files        map[int64][]byte
	requireToken bool
	redirect     string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "")
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key := signing.Key{ID: signing.KeyID(public), PublicKey: public, Repository: fixtureRepository, Status: signing.Active, IntroducedRevision: 1}
	return &fixture{t: t, keyring: &signing.Keyring{Revision: 1, Keys: []signing.Key{key}},
		private: private, releases: map[string]release{}, files: map[int64][]byte{}}
}

func (f *fixture) sign(version, tag string, tested bool, packages ...string) {
	f.t.Helper()
	r := release{Tag: tag}
	add := func(name string, data []byte) {
		id := int64(len(f.files) + 1)
		f.files[id] = data
		r.Assets = append(r.Assets, asset{ID: id, Name: name})
	}
	root := manifest.ReleaseRoot{Schema: 1, Release: version, Repository: fixtureRepository, Tag: tag,
		Commit: strings.Repeat("a", 40), Signature: &manifest.ReleaseSignature{Algorithm: "ed25519", KeyID: f.keyring.Keys[0].ID, PolicyRevision: 1}}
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
		var compressed bytes.Buffer
		writer := zip.NewWriter(&compressed)
		entry, err := writer.Create("meta/mod.toml")
		if err != nil {
			f.t.Fatal(err)
		}
		if _, err := entry.Write(data); err != nil {
			f.t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			f.t.Fatal(err)
		}
		filename := name + ".zip"
		add(filename, compressed.Bytes())
		root.Artifacts = append(root.Artifacts, manifest.ReleaseArtifact{PackageID: name, Asset: filename, Version: version,
			ArchiveSize: int64(compressed.Len()), ArchiveSHA256: manifest.SHA256(compressed.Bytes()), ManifestPath: "meta/mod.toml",
			PackageManifestSize: int64(len(data)), PackageManifestSHA256: manifest.SHA256(data)})
	}
	rootBytes, err := manifest.CanonicalRelease(root)
	if err != nil {
		f.t.Fatal(err)
	}
	add(manifestAsset, rootBytes)
	add(signatureAsset, ed25519.Sign(f.private, rootBytes))
	f.releases[tag] = r
}

func (f *fixture) client() *Client {
	f.t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	return &Client{APIBaseURL: server.URL, Keyring: f.keyring}
}
