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

func TestParseShortSource(t *testing.T) {
	want, err := ParseSourceURL("https://github.com/Owner/repo/path@1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ParseSourceURL("github:Owner/repo/path@1.2.3"); err != nil || got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, bad := range []string{"github:owner@1.2.3", "github:/owner/repo@1.2.3", "github:https://github.com/owner/repo@1.2.3"} {
		if got, err := ParseSourceURL(bad); err == nil {
			t.Errorf("%s accepted as %+v", bad, got)
		}
	}
}
