package github

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

// rotation is a repository whose first key is revoked.
type rotation struct {
	*fixture
	retired, current ed25519.PrivateKey
}

func newRotation(t *testing.T) rotation {
	f := newFixture(t)
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f.keyring.Keys = append(f.keyring.Keys, signing.Key{
		ID: signing.KeyID(public), PublicKey: public, Repository: fixtureRepository,
		Status: signing.Active, IntroducedRevision: 1,
	})
	f.keyring.Keys[0].Status = signing.Revoked
	return rotation{f, f.private, private}
}

// publish signs a package. The tested flag changes the package bytes.
func (r rotation) publish(key ed25519.PrivateKey, product, version string, tested bool, packages ...string) {
	if packages == nil {
		packages = []string{"memory-bridge"}
	}
	r.private = key
	r.signProduct(product, version, "v"+product, tested, packages...)
}

func bareRepository(selector string) resolver.SourceSelector {
	return resolver.SourceSelector{RepositoryURL: fixtureRepository, Selector: selector}
}

var testedTarget = manifest.Target{Game: "motortown", GameBuild: "0.7.12-B100"}

func (r rotation) want(client *Client, selector, tag string) {
	r.t.Helper()
	for _, source := range []resolver.SourceSelector{bridge(selector), bareRepository(selector)} {
		result, err := client.Resolve(r.t.Context(), source, testedTarget)
		if err != nil {
			r.t.Errorf("%s (path %q): %v", selector, source.PackagePath, err)
			continue
		}
		if result.Root.Tag != tag || result.Root.Signature.KeyID != signing.KeyID(r.current.Public().(ed25519.PublicKey)) {
			r.t.Errorf("%s (path %q) selected %s, expected %s", selector, source.PackagePath, result.Root.Tag, tag)
		}
		result.Close()
	}
}

func (r rotation) reject(client *Client, selector, text string) {
	r.t.Helper()
	for _, source := range []resolver.SourceSelector{bridge(selector), bareRepository(selector)} {
		result, err := client.Resolve(r.t.Context(), source, testedTarget)
		if err == nil {
			r.t.Errorf("%s (path %q) installed %s", selector, source.PackagePath, result.Root.Tag)
			result.Close()
		} else if !errors.Is(err, signing.ErrRevokedKey) || !strings.Contains(err.Error(), text) {
			r.t.Errorf("%s (path %q): %v", selector, source.PackagePath, err)
		}
	}
}

func TestRepublishedPackageSurvivesRevocation(t *testing.T) {
	r := newRotation(t)
	r.publish(r.retired, "1.0.0", "1.0.0", true)
	r.publish(r.current, "1.1.0", "1.0.0", true)
	client := r.client()
	for _, selector := range []string{"1.0.0", resolver.Latest, resolver.LatestCompatible} {
		r.want(client, selector, "v1.1.0")
	}
	if _, err := client.ResolveTag(t.Context(), bridge("1.0.0"), "v1.0.0"); !errors.Is(err, signing.ErrRevokedKey) {
		t.Fatalf("pinned retired release: %v", err)
	}
	expired := time.Now().Add(-time.Hour)
	r.keyring.Keys[0].Status, r.keyring.Keys[0].NotAfter = signing.Active, &expired
	for _, selector := range []string{"1.0.0", resolver.Latest, resolver.LatestCompatible} {
		r.want(client, selector, "v1.1.0")
	}
}

func TestExactVersionIgnoresUnrelatedRetiredRelease(t *testing.T) {
	r := newRotation(t)
	r.publish(r.retired, "0.9.0", "0.5.0", true)
	r.publish(r.current, "1.1.0", "0.6.0", true)
	client := r.client()
	for _, selector := range []string{"0.6.0", resolver.Latest, resolver.LatestCompatible} {
		r.want(client, selector, "v1.1.0")
	}
	r.reject(client, "0.5.0", "re-publish the package under a current key")
	if _, err := client.Resolve(t.Context(), bridge("0.7.0"), testedTarget); !errors.Is(err, resolver.ErrPackageNotFound) {
		t.Fatalf("absent version: %v", err)
	}
}

// Retired bytes that are also signed by a current key were already weighed by
// compatibility, so they do not block an older compatible version.
func TestLatestCompatibleIgnoresRepublishedIncompatibleVersion(t *testing.T) {
	r := newRotation(t)
	r.publish(r.current, "1.0.0", "1.0.0", true)
	r.publish(r.retired, "2.0.0", "2.0.0", false)
	r.publish(r.current, "3.0.0", "2.0.0", false)
	r.want(r.client(), "2.0.0", "v3.0.0")
	result, err := r.client().Resolve(t.Context(), bridge(resolver.LatestCompatible), testedTarget)
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close()
	if result.Package.Version != "1.0.0" {
		t.Fatalf("selected %s", result.Package.Version)
	}
}

// The holder of a revoked key can still publish to the repository.
func TestRevokedKeyHolderCannotInstallOrDowngrade(t *testing.T) {
	setup := func(t *testing.T) rotation {
		r := newRotation(t)
		r.publish(r.current, "1.0.0", "0.9.0", true)
		r.publish(r.current, "2.0.0", "1.0.0", true)
		return r
	}
	for _, product := range []string{"0.1.0", "1.0.0-rc.1", "3.0.0"} {
		t.Run("same version, different bytes in "+product, func(t *testing.T) {
			r := setup(t)
			r.publish(r.retired, product, "1.0.0", false)
			client := r.client()
			r.reject(client, "1.0.0", "different contents")
			r.reject(client, resolver.Latest, "v"+product)
			r.reject(client, resolver.LatestCompatible, "v"+product)
			r.want(client, "0.9.0", "v1.0.0")
		})
		t.Run("higher version in "+product, func(t *testing.T) {
			r := setup(t)
			r.publish(r.retired, product, "9.0.0", true)
			client := r.client()
			r.reject(client, "9.0.0", "re-publish")
			r.reject(client, resolver.Latest, "v"+product)
			r.reject(client, resolver.LatestCompatible, "v"+product)
			r.want(client, "1.0.0", "v2.0.0")
		})
	}
	t.Run("release under the package version tag", func(t *testing.T) {
		r := setup(t)
		r.private = r.retired
		r.signProduct("1.0.0", "1.0.0", "federation-v1.0.0", false, "memory-bridge")
		r.reject(r.client(), "1.0.0", "different contents")
	})
	t.Run("same bytes in a newer release", func(t *testing.T) {
		r := setup(t)
		r.publish(r.retired, "3.0.0", "1.0.0", true)
		r.want(r.client(), "1.0.0", "v2.0.0")
		r.reject(r.client(), resolver.Latest, "v3.0.0")
	})
}

// Only a valid signature by a known key makes a release retired.
func TestRetiredToleranceRequiresKnownKeyAndValidSignature(t *testing.T) {
	for name, damage := range map[string]func(rotation){
		"unknown key": func(r rotation) { r.keyring.Keys = r.keyring.Keys[1:] },
		"invalid signature": func(r rotation) {
			signature, err := r.releases["v1.0.0"].asset(signatureAsset)
			if err != nil {
				r.t.Fatal(err)
			}
			r.files[signature.ID][0] ^= 0xff
		},
		"malformed root": func(r rotation) {
			root, err := r.releases["v1.0.0"].asset(manifestAsset)
			if err != nil {
				r.t.Fatal(err)
			}
			r.files[root.ID] = []byte("{}")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRotation(t)
			r.publish(r.retired, "1.0.0", "1.0.0", true)
			r.publish(r.current, "1.1.0", "1.0.0", true)
			r.publish(r.current, "1.2.0", "1.1.0", true)
			damage(r)
			for _, selector := range []string{"1.0.0", resolver.Latest, resolver.LatestCompatible} {
				if result, err := r.client().Resolve(t.Context(), bridge(selector), testedTarget); err == nil {
					t.Errorf("%s installed %s", selector, result.Root.Tag)
					result.Close()
				}
			}
		})
	}
}

func TestAmbiguousRetiredReleaseNeedsPackagePath(t *testing.T) {
	r := newRotation(t)
	r.publish(r.retired, "0.9.0", "1.0.0", true, "memory-bridge", "other")
	r.publish(r.current, "1.1.0", "1.0.0", true)
	client := r.client()
	wantTag(t, client, "1.0.0", "v1.1.0")
	if _, err := client.Resolve(t.Context(), bareRepository("1.0.0"), testedTarget); !errors.Is(err, resolver.ErrAmbiguousPackage) {
		t.Fatalf("ambiguous retired release: %v", err)
	}
}
