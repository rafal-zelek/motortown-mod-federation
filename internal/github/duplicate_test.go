package github

import (
	"crypto/ed25519"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

func bridge(selector string) resolver.SourceSelector {
	return resolver.SourceSelector{RepositoryURL: fixtureRepository, PackagePath: "memory-bridge", Selector: selector}
}

func wantTag(t *testing.T, client *Client, selector, tag string) {
	t.Helper()
	result, err := client.Resolve(t.Context(), bridge(selector), manifest.Target{Game: "motortown", GameBuild: "0.7.12-B100"})
	if err != nil {
		t.Fatalf("%s: %v", selector, err)
	}
	defer result.Close()
	if result.Root.Tag != tag {
		t.Fatalf("%s selected %s, expected %s", selector, result.Root.Tag, tag)
	}
}

func TestPackageCarriedByLaterReleases(t *testing.T) {
	f := newFixture(t)
	client := f.client()
	carry := func(product string) {
		f.signProduct(product, "1.0.0", "v"+product, true, "memory-bridge")
	}
	// Only prereleases: the oldest one.
	carry("8.0.0-rc.2")
	carry("8.0.0-rc.1")
	wantTag(t, client, "1.0.0", "v8.0.0-rc.1")
	// A stable release outranks older prereleases.
	carry("9.0.0")
	for _, product := range []string{"", "10.0.0-rc.1", "10.0.0", "11.0.0"} {
		if product != "" {
			carry(product)
		}
		for _, selector := range []string{"1.0.0", resolver.Latest, resolver.LatestCompatible} {
			wantTag(t, client, selector, "v9.0.0")
		}
	}
}

func TestExactVersionWithDifferentBytes(t *testing.T) {
	f := newFixture(t)
	f.signProduct("9.0.0", "1.0.0", "v9.0.0", true, "memory-bridge")
	f.signProduct("10.0.0", "1.0.0", "v10.0.0", false, "memory-bridge")
	_, err := f.client().Resolve(t.Context(), bridge("1.0.0"), manifest.Target{})
	if err == nil || !strings.Contains(err.Error(), `"v9.0.0"`) || !strings.Contains(err.Error(), `"v10.0.0"`) {
		t.Fatalf("expected both tags in the error, got %v", err)
	}
}

func TestExactVersionRejectsUnverifiableCarrier(t *testing.T) {
	for _, tag := range []string{"v9.0.0", "v10.0.0"} {
		f := newFixture(t)
		f.signProduct("9.0.0", "1.0.0", "v9.0.0", true, "memory-bridge")
		f.signProduct("10.0.0", "1.0.0", "v10.0.0", true, "memory-bridge")
		signature, err := f.releases[tag].asset(signatureAsset)
		if err != nil {
			t.Fatal(err)
		}
		f.files[signature.ID][0] ^= 0xff
		_, err = f.client().Resolve(t.Context(), bridge("1.0.0"), manifest.Target{})
		if err == nil || !strings.Contains(err.Error(), tag) {
			t.Fatalf("%s: unverifiable release was not rejected: %v", tag, err)
		}
	}
}

func TestLatestRollbackBoundUsesNewestCarrier(t *testing.T) {
	f := newFixture(t)
	retiredPrivate := f.private
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f.keyring.Keys = append(f.keyring.Keys, signing.Key{
		ID: signing.KeyID(public), PublicKey: public, Repository: fixtureRepository,
		Status: signing.Active, IntroducedRevision: 1,
	})
	f.signProduct("2.0.0", "0.9.0", "v2.0.0", true, "memory-bridge")
	f.keyring.Keys[0].Status = signing.Revoked
	f.private = private
	f.signProduct("1.0.0", "1.0.0", "federation-v1.0.0", true, "memory-bridge")
	f.signProduct("3.0.0", "1.0.0", "v3.0.0", true, "memory-bridge")
	wantTag(t, f.client(), resolver.Latest, "federation-v1.0.0")
	// A retired release newer than every carrier still blocks a downgrade.
	f.private = retiredPrivate
	f.signProduct("4.0.0", "0.9.0", "v4.0.0", true, "memory-bridge")
	f.private = private
	if _, err := f.client().Resolve(t.Context(), bridge(resolver.Latest), manifest.Target{}); err == nil {
		t.Fatal("expected the newer retired release to block latest")
	}
}
