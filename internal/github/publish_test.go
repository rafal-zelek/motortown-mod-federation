package github

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

func TestPublishSharedReleaseIdempotentAndConflict(t *testing.T) {
	t.Run("without attestation", func(t *testing.T) { testPublishSharedRelease(t, nil) })
	t.Run("with attestation", func(t *testing.T) { testPublishSharedRelease(t, []byte(`{"mediaType":"bundle"}`+"\n")) })
}

func testPublishSharedRelease(t *testing.T, attestation []byte) {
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
	ring, _ := json.Marshal(f.keyring)
	if err := os.WriteFile(filepath.Join(work, "trusted.json"), ring, 0600); err != nil {
		t.Fatal(err)
	}
	recipe := filepath.Join(work, "creator-release.toml")
	if err := os.WriteFile(recipe, []byte(baselineRecipe), 0600); err != nil {
		t.Fatal(err)
	}
	f.commit = strings.Repeat("a", 40)
	key := filepath.Join(work, "seed")
	if err := os.WriteFile(key, f.private.Seed(), 0600); err != nil {
		t.Fatal(err)
	}
	spec, cleanup, err := fedrelease.LoadCreatorRecipe(recipe, input, fedrelease.RecipeOptions{Commit: f.commit, KeyFile: key})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	directory := filepath.Join(work, "release")
	if _, err := fedrelease.Bundle(t.Context(), spec.RecipeInputDir(), spec, fedrelease.BundleOptions{OutputDir: directory, KeyFile: key}); err != nil {
		t.Fatal(err)
	}
	if attestation != nil {
		if err := os.WriteFile(filepath.Join(directory, fedrelease.AttestationName), attestation, 0600); err != nil {
			t.Fatal(err)
		}
	}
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
	client := &Client{APIBaseURL: server.URL, Keyring: f.keyring}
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
	if !bytes.Equal(resolved.Attestation, attestation) || (resolved.Attestation == nil) != (attestation == nil) {
		t.Fatalf("read the attestation %q, want %q", resolved.Attestation, attestation)
	}
	resolved.Close()
	baseline := filepath.Join(work, "baseline")
	tag, err := client.FetchBaseline(t.Context(), fixtureRepository, "mods-v", "1.11.0", baseline)
	if err != nil || tag != spec.Release.Tag {
		t.Fatalf("fetch envelope baseline: %s, %v", tag, err)
	}
	if _, err := fedrelease.Verify(filepath.Join(baseline, fedrelease.RootName), f.keyring); err != nil {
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
		t.Fatal("missing signed manifest in envelope fixture")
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
	if err := os.WriteFile(filepath.Join(directory, fedrelease.AttestationName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Publish(t.Context(), directory); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("expected broken attestation rejection, got %v", err)
	}
	if err := os.Remove(filepath.Join(directory, fedrelease.AttestationName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "extra"), []byte("extra"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Publish(t.Context(), directory); err == nil || !strings.Contains(err.Error(), "undeclared") {
		t.Fatalf("expected extra file rejection, got %v", err)
	}
}
