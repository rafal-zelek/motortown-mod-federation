package github

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

func TestPublishSharedReleaseIdempotentAndConflict(t *testing.T) {
	f := newFixture(t)
	t.Setenv("GH_TOKEN", "fixture-token")
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "fixture-token")
	work := t.TempDir()
	input := filepath.Join(work, "dist")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "file.txt"), []byte("mod"), 0600); err != nil {
		t.Fatal(err)
	}
	recipe := filepath.Join(work, "creator-release.toml")
	if err := os.WriteFile(recipe, []byte(baselineRecipe), 0600); err != nil {
		t.Fatal(err)
	}
	f.commit = strings.Repeat("a", 40)
	spec, cleanup, err := fedrelease.LoadCreatorRecipe(recipe, input, fedrelease.RecipeOptions{Commit: f.commit})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	directory := filepath.Join(work, "release")
	if _, err := fedrelease.Bundle(t.Context(), spec.RecipeInputDir(), spec, fedrelease.BundleOptions{OutputDir: directory}); err != nil {
		t.Fatal(err)
	}
	f.sigstore.AttestRelease(directory)
	var uploaded []byte
	uploads := 0
	notes, edits := "Product notes.\r\n", 0
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Errorf("missing GH_TOKEN for %s", r.URL.Path)
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/repos/acme/game-mod/releases":
			assets := []map[string]any{{"id": 9, "name": "companion-server.zip"}}
			if uploaded != nil {
				assets = append(assets, map[string]any{"id": 10, "name": EnvelopeName})
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "tag_name": spec.Release.Tag, "draft": false, "assets": assets}})
		case "/repos/acme/game-mod/releases/tags/" + spec.Release.Tag:
			assets := []map[string]any{{"id": 9, "name": "companion-server.zip"}}
			if uploaded != nil {
				assets = append(assets, map[string]any{"id": 10, "name": EnvelopeName})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "tag_name": spec.Release.Tag, "draft": false, "upload_url": server.URL + "/repos/acme/game-mod/releases/7/assets{?name,label}", "assets": assets})
		case "/repos/acme/game-mod/commits/refs/tags/" + spec.Release.Tag:
			_ = json.NewEncoder(w).Encode(map[string]any{"sha": f.commit})
		case "/repos/acme/game-mod/releases/7":
			if r.Method == http.MethodPatch {
				var params map[string]string
				_ = json.NewDecoder(r.Body).Decode(&params)
				if len(params) != 1 {
					t.Errorf("changed more than the notes: %v", params)
				}
				// GitHub may return the notes with other line ends.
				notes = strings.ReplaceAll(params["body"], "\n", "\r\n")
				edits++
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "tag_name": spec.Release.Tag, "body": notes})
		case "/repos/acme/game-mod/releases/7/assets":
			if r.Method != http.MethodPost || r.URL.Query().Get("name") != EnvelopeName {
				t.Errorf("bad upload request %s", r.URL)
				w.WriteHeader(400)
				return
			}
			uploads++
			uploaded, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
		case "/repos/acme/game-mod/releases/assets/10":
			_, _ = w.Write(uploaded)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := &Client{APIBaseURL: server.URL, Trust: f.trust()}
	first, err := client.Publish(t.Context(), directory)
	if err != nil || first.Status != "published" || uploads != 1 {
		t.Fatalf("first publish: %+v, %v, uploads %d", first, err, uploads)
	}
	z, err := zip.NewReader(bytes.NewReader(uploaded), int64(len(uploaded)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := z.Open(fedrelease.RootName); err != nil {
		t.Fatal(err)
	}
	resolved, err := client.ResolveTag(t.Context(), resolver.SourceSelector{RepositoryURL: fixtureRepository, PackagePath: "core", Selector: spec.Release.Version}, spec.Release.Tag)
	if err != nil {
		t.Fatalf("read published envelope: %v", err)
	}
	if resolved.Package.ID != "test.core" {
		t.Fatalf("wrong published package: %s", resolved.Package.ID)
	}
	resolved.Close()
	baseline := filepath.Join(work, "baseline")
	tag, err := client.FetchBaseline(t.Context(), fixtureRepository, "mods-v", "1.11.0", baseline)
	if err != nil || tag != spec.Release.Tag {
		t.Fatalf("fetch envelope baseline: %s, %v", tag, err)
	}
	if _, err := fedrelease.Verify(filepath.Join(baseline, fedrelease.RootName)); err != nil {
		t.Fatalf("baseline verification: %v", err)
	}
	second, err := client.Publish(t.Context(), directory)
	if err != nil || second.Status != "already-published" || second.SHA256 != first.SHA256 || uploads != 1 {
		t.Fatalf("retry: %+v, %v, uploads %d", second, err, uploads)
	}
	if notes != "Product notes.\r\n\r\nNot scanned by VirusTotal" || edits != 1 {
		t.Fatalf("release notes %q after %d edits", notes, edits)
	}
	position := int64(-1)
	for _, member := range z.File {
		if member.Name == fedrelease.RootName {
			position, err = member.DataOffset()
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if position < 0 {
		t.Fatal("missing release manifest in envelope fixture")
	}
	uploaded[position] ^= 0xff
	if _, err := client.ResolveTag(t.Context(), resolver.SourceSelector{RepositoryURL: fixtureRepository, PackagePath: "core", Selector: spec.Release.Version}, spec.Release.Tag); err == nil {
		t.Fatal("accepted corrupt published envelope")
	}
	if _, err := client.Publish(t.Context(), directory); err == nil || !strings.Contains(err.Error(), "different bytes") {
		t.Fatalf("expected immutable conflict, got %v", err)
	}
	if uploads != 1 {
		t.Fatalf("conflict performed upload: %d", uploads)
	}
	f.commit = strings.Repeat("b", 40)
	if _, err := client.Publish(t.Context(), directory); err == nil || !strings.Contains(err.Error(), "resolves to") {
		t.Fatalf("expected tag mismatch, got %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "extra"), []byte("extra"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Publish(t.Context(), directory); err == nil || !strings.Contains(err.Error(), "undeclared") {
		t.Fatalf("expected extra file rejection, got %v", err)
	}
}

// Nothing reaches GitHub without an attestation that mtpm would accept.
func TestPublishRequiresGoodAttestation(t *testing.T) {
	name := fedrelease.AttestationName
	for _, test := range []struct {
		name, want string
		change     func(t *testing.T, sigstore *attesttest.Sigstore, directory string)
	}{
		{"missing", "no GitHub attestation", func(t *testing.T, _ *attesttest.Sigstore, directory string) {
			if err := os.Remove(filepath.Join(directory, name)); err != nil {
				t.Fatal(err)
			}
		}},
		{"not JSON", "invalid attestation", func(t *testing.T, _ *attesttest.Sigstore, directory string) {
			if err := os.WriteFile(filepath.Join(directory, name), []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"another release", "does not cover the file", func(t *testing.T, s *attesttest.Sigstore, directory string) {
			s.AttestRelease(directory, func(c *attesttest.Claims) { c.Subjects = []string{strings.Repeat("0", 64)} })
		}},
		{"another repository", "belongs to the repository", func(t *testing.T, s *attesttest.Sigstore, directory string) {
			s.AttestRelease(directory, func(c *attesttest.Claims) { c.Repository = "https://github.com/evil/mod" })
		}},
		{"workflow called by commit", "only a release tag of Federation", func(t *testing.T, s *attesttest.Sigstore, directory string) {
			s.AttestRelease(directory, func(c *attesttest.Claims) { c.Workflow = attesttest.Workflow + "@" + strings.Repeat("a", 40) })
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, client, directory := attestedBundle(t, "1.2.3", "v1.2.3")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("asked GitHub before the check: %s %s", r.Method, r.URL)
				http.NotFound(w, r)
			}))
			defer server.Close()
			client.APIBaseURL = server.URL
			test.change(t, f.sigstore, directory)
			for _, publish := range []func(context.Context, string) (PublishResult, error){client.Publish, client.PublishCreatingRelease} {
				if _, err := publish(t.Context(), directory); err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("want %q, got %v", test.want, err)
				}
			}
		})
	}
}
