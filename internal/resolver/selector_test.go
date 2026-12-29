package resolver

import (
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

func TestParseSourceURL(t *testing.T) {
	for _, selector := range []string{"1.2.3", "1.2.3-beta+build", Latest, LatestCompatible} {
		got, err := ParseSourceURL("https://github.com/Owner/Project/mods/memory-bridge@" + selector)
		if err != nil || got != (SourceSelector{"https://github.com/owner/project", "mods/memory-bridge", "", selector}) {
			t.Fatalf("ParseSourceURL(%q) = %+v, %v", selector, got, err)
		}
	}
	for _, value := range []string{
		"https://github.com/o/r",
		"https://github.com/o/r@main",
		"https://github.com/o/r@^1.0.0",
		"https://github.com/o/r@1.x",
		"https://github.com/o/r@latest?token=x",
		"https://github.com/o/r/%2f@latest",
		"https://github.com/o/r/../else@latest",
		"https://github.com:443/o/r@latest",
		"https://TOKEN@github.com/o/r@latest",
		"https://github.com.evil.test/o/r@latest",
	} {
		if _, err := ParseSourceURL(value); err == nil {
			t.Errorf("accepted invalid URL %q", value)
		}
	}
}

func TestSelectArtifact(t *testing.T) {
	root := manifest.ReleaseRoot{Artifacts: []manifest.ReleaseArtifact{
		{PackageID: "dedicated", PackagePath: "dedicated-prod", Asset: "dedicated-prod.zip"},
		{PackageID: "memory-bridge", Asset: "memory-bridge.zip"},
	}}
	for _, name := range []string{"dedicated-prod", "memory-bridge"} {
		artifact, err := SelectArtifact(root, name)
		if err != nil || artifact.Asset != name+".zip" {
			t.Fatalf("SelectArtifact(%q) = %+v, %v", name, artifact, err)
		}
	}
	if _, err := SelectArtifact(root, ""); err == nil {
		t.Fatal("allowed ambiguous repository")
	}
}
