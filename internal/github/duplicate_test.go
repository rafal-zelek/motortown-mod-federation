package github

import (
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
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
		f.attestProduct(product, "1.0.0", "v"+product, true, "memory-bridge")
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
	f.attestProduct("9.0.0", "1.0.0", "v9.0.0", true, "memory-bridge")
	f.attestProduct("10.0.0", "1.0.0", "v10.0.0", false, "memory-bridge")
	_, err := f.client().Resolve(t.Context(), bridge("1.0.0"), manifest.Target{})
	if err == nil || !strings.Contains(err.Error(), `"v9.0.0"`) || !strings.Contains(err.Error(), `"v10.0.0"`) {
		t.Fatalf("expected both tags in the error, got %v", err)
	}
}

func TestExactVersionRejectsUnverifiableCarrier(t *testing.T) {
	for _, tag := range []string{"v9.0.0", "v10.0.0"} {
		f := newFixture(t)
		f.attestProduct("9.0.0", "1.0.0", "v9.0.0", true, "memory-bridge")
		f.attestProduct("10.0.0", "1.0.0", "v10.0.0", true, "memory-bridge")
		f.change(tag, fedrelease.AttestationName, flip)
		_, err := f.client().Resolve(t.Context(), bridge("1.0.0"), manifest.Target{})
		if err == nil || !strings.Contains(err.Error(), tag) {
			t.Fatalf("%s: unverifiable release was not rejected: %v", tag, err)
		}
	}
}
