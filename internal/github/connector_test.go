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
	"time"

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

	for _, name := range []string{manifestAsset, signatureAsset, EnvelopeName} {
		f.releases["federation-v3.0.0"] = release{Tag: "federation-v3.0.0", Assets: []asset{{99999, name}}}
		for _, selector := range []string{"2.5.0", resolver.Latest, resolver.LatestCompatible} {
			source.Selector = selector
			if _, err := client.Resolve(t.Context(), source, manifest.Target{}); err == nil || errors.Is(err, resolver.ErrPackageNotFound) {
				t.Fatalf("%s beside a federation release with only %s: %v", selector, name, err)
			}
		}
	}
}

func TestEmptyFederationReleaseIsIgnored(t *testing.T) {
	f := newFixture(t)
	f.signProduct("2.0.0", "1.0.0", "v2.0.0", true, "memory-bridge")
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

func TestDiscoveryAfterKeyRotation(t *testing.T) {
	f := newFixture(t)
	f.sign("1.0.0", "federation-v1.0.0", true, "memory-bridge")
	retiredPrivate := f.private

	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f.private = private
	f.keyring.Revision = 2
	f.keyring.Keys[0].Status = signing.Revoked
	f.keyring.Keys = append(f.keyring.Keys, signing.Key{
		ID: signing.KeyID(public), PublicKey: public, Repository: fixtureRepository,
		Status: signing.Active, IntroducedRevision: 2,
	})
	f.sign("2.0.0", "federation-v2.0.0", true, "memory-bridge")
	client := f.client()
	source := resolver.SourceSelector{RepositoryURL: fixtureRepository, PackagePath: "memory-bridge"}
	target := manifest.Target{Game: "motortown", GameBuild: "0.7.12-B100"}
	for _, selector := range []string{resolver.Latest, resolver.LatestCompatible} {
		source.Selector = selector
		resolved, err := client.Resolve(t.Context(), source, target)
		if err != nil {
			t.Fatal(err)
		}
		if resolved.Package.Version != "2.0.0" || len(resolved.Warnings) != 1 ||
			!strings.Contains(resolved.Warnings[0], "federation-v1.0.0") {
			t.Fatalf("unexpected resolution after rotation: %+v", resolved)
		}
		resolved.Close()
	}

	source.Selector = "1.0.0"
	if _, err := client.Resolve(t.Context(), source, target); !errors.Is(err, signing.ErrRevokedKey) {
		t.Fatalf("exact selector must still reject revoked releases: %v", err)
	}
	if _, err := client.ResolveTag(t.Context(), source, "federation-v1.0.0"); !errors.Is(err, signing.ErrRevokedKey) {
		t.Fatalf("pinned tag must still reject revoked releases: %v", err)
	}

	expiration := time.Now().Add(-time.Hour)
	f.keyring.Keys[0].Status, f.keyring.Keys[0].NotAfter = signing.Active, &expiration
	source.Selector = resolver.Latest
	resolved, err := client.Resolve(t.Context(), source, target)
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Warnings) != 1 || !strings.Contains(resolved.Warnings[0], "expired") {
		t.Fatalf("expected a skipped-expired-release warning, got %v", resolved.Warnings)
	}
	resolved.Close()
	f.keyring.Keys[0].Status, f.keyring.Keys[0].NotAfter = signing.Revoked, nil

	const newest = "federation-v3.0.0"
	f.sign("3.0.0", newest, true, "memory-bridge")
	sig, err := f.releases[newest].asset(signatureAsset)
	if err != nil {
		t.Fatal(err)
	}
	f.files[sig.ID][0] ^= 0xff
	for _, selector := range []string{resolver.Latest, resolver.LatestCompatible} {
		source.Selector = selector
		if _, err := client.Resolve(t.Context(), source, target); err == nil ||
			!strings.Contains(err.Error(), "signature verification failed") {
			t.Fatalf("discovery silently downgraded past corrupt newer release: %v", err)
		}
	}
	f.private = retiredPrivate
	f.sign("3.0.0", newest, true, "memory-bridge")
	for _, selector := range []string{resolver.Latest, resolver.LatestCompatible} {
		source.Selector = selector
		if _, err := client.Resolve(t.Context(), source, target); !errors.Is(err, signing.ErrRevokedKey) {
			t.Fatalf("discovery silently downgraded past revoked newer release: %v", err)
		}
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
	commit       string
	noAPI        bool     // fail the test on any REST API request
	requests     []string // paths in order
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
	f.signProduct(version, version, tag, tested, packages...)
}

// signProduct publishes package version inside an independently versioned
// product release. Equal inputs give byte-identical package archives.
func (f *fixture) signProduct(product, version, tag string, tested bool, packages ...string) {
	f.t.Helper()
	r := release{Tag: tag}
	add := func(name string, data []byte) {
		id := int64(len(f.files) + 1)
		f.files[id] = data
		r.Assets = append(r.Assets, asset{ID: id, Name: name})
	}
	public := f.private.Public().(ed25519.PublicKey)
	root := manifest.ReleaseRoot{Schema: 1, Release: product, Repository: fixtureRepository, Tag: tag,
		Commit: strings.Repeat("a", 40), Signature: &manifest.ReleaseSignature{Algorithm: "ed25519", KeyID: signing.KeyID(public), PolicyRevision: f.keyring.Revision}}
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
	return &Client{APIBaseURL: server.URL, Keyring: f.keyring}
}
