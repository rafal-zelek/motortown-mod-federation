package commands

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

func TestReviewEscapesPublisherText(t *testing.T) {
	sha := strings.Repeat("a", 64)
	release := &github.Resolved{
		Package:  manifest.PackageManifest{ID: "demo", Version: "1.0.0"},
		Artifact: manifest.ReleaseArtifact{Asset: "demo.zip", ArchiveSHA256: sha},
		Root: manifest.ReleaseRoot{Security: &manifest.ReleaseSecurity{Findings: []manifest.ReleaseFinding{{
			Provider: "virustotal", Artifact: "demo.zip", ArtifactSHA256: sha, Category: "malicious",
			Engine: "Engine\x1b[8m", Label: "label",
			AuthorDisposition: &manifest.AuthorDisposition{
				Status: "false-positive", Claim: "safe\x1b[2J\x1b[H", Rationale: "forged\nWARNING: line\r\u009b1A",
			},
		}}}},
	}
	var out bytes.Buffer
	result, err := (Service{Output: &out}).review(t.Context(), manifest.SecurityPolicy{}, manifest.SecurityPolicy{}, release, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (Service{Output: &out}).review(t.Context(), manifest.SecurityPolicy{}, manifest.SecurityPolicy{}, release, nil, true); err != nil {
		t.Fatal(err)
	}
	got := out.String() + result.refusal
	if strings.ContainsAny(got, "\x1b\r\u009b") || strings.Contains(got, "\nWARNING: line") {
		t.Fatalf("control characters reached the output: %q", got)
	}
	for _, want := range []string{`safe\x1b[2J\x1b[H`, `forged\nWARNING: line\r\u009b1A`, `Engine\x1b[8m`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
}
