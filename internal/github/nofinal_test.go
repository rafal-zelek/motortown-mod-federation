package github

import (
	"errors"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

func TestLatestWithoutFinalReleaseNamesNewestPrerelease(t *testing.T) {
	f := newFixture(t)
	for _, version := range []string{"0.1.0-rc.2", "0.1.0-rc.10", "0.1.0-rc.1"} {
		tag := "v" + version
		f.attest(version, tag, false, "memory-bridge")
		r := f.releases[tag]
		r.Prerelease = true
		f.releases[tag] = r
	}
	_, err := f.client().Resolve(t.Context(), bridge(resolver.Latest), manifest.Target{})
	var none *NoFinalReleaseError
	if !errors.As(err, &none) || !errors.Is(err, resolver.ErrPackageNotFound) || none.Newest != "0.1.0-rc.10" {
		t.Fatalf("got %#v: %v", none, err)
	}
}
