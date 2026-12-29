package github

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func standalonePublishFixture(t *testing.T, version, tag string) (*Client, string, string) {
	t.Helper()
	f, client, directory := attestedBundle(t, version, tag)
	return client, directory, f.commit
}

// attestedBundle is a release directory that is ready to be published.
func attestedBundle(t *testing.T, version, tag string) (*fixture, *Client, string) {
	t.Helper()
	f := newFixture(t)
	t.Setenv("GH_TOKEN", "fixture-token")
	work := t.TempDir()
	input := filepath.Join(work, "dist")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"dist/file.txt": []byte("mod"), "creator-release.toml": []byte(baselineRecipe),
	} {
		if err := os.WriteFile(filepath.Join(work, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	spec, cleanup, err := fedrelease.LoadCreatorRecipe(filepath.Join(work, "creator-release.toml"), input, fedrelease.RecipeOptions{
		Version: version, Tag: tag, Commit: f.commit,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	directory := filepath.Join(work, "release")
	if _, err := fedrelease.Bundle(t.Context(), spec.RecipeInputDir(), spec, fedrelease.BundleOptions{OutputDir: directory}); err != nil {
		t.Fatal(err)
	}
	f.sigstore.AttestRelease(directory)
	return f, &Client{Trust: f.trust()}, directory
}

func TestPublishStandaloneResumesDraft(t *testing.T) {
	for _, channel := range []struct {
		version, latest string
		prerelease      bool
		neverLatest     bool
	}{
		{"1.2.3", "legacy", false, false},
		{"1.2.3", "false", false, true},
		{"1.2.3-rc.2", "false", true, false},
	} {
		t.Run(fmt.Sprintf("%s latest=%s", channel.version, channel.latest), func(t *testing.T) {
			tag := "v" + channel.version
			client, directory, commit := standalonePublishFixture(t, channel.version, tag)
			client.NeverLatest = channel.neverLatest
			const path = "/repos/acme/game-mod"
			var writes []string
			var release map[string]any
			var uploaded []byte
			var tagCommit string
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture-token" {
					t.Errorf("missing scoped token for %s", r.URL)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if r.Method != http.MethodGet {
					writes = append(writes, r.Method+" "+r.URL.Path)
				}
				switch r.Method + " " + r.URL.Path {
				case "GET " + path + "/releases/tags/" + tag:
					if release == nil || release["draft"] == true {
						http.NotFound(w, r)
						return
					}
					_ = json.NewEncoder(w).Encode(release)
				case "GET " + path + "/releases":
					list := []map[string]any{}
					if release != nil {
						list = append(list, release)
					}
					_ = json.NewEncoder(w).Encode(list)
				case "GET " + path + "/commits/" + commit:
					_ = json.NewEncoder(w).Encode(map[string]string{"sha": commit})
				case "GET " + path + "/commits/refs/tags/" + tag:
					if tagCommit == "" {
						// What GitHub really returns for a missing ref.
						http.Error(w, `{"message":"No commit found for SHA: refs/tags/`+tag+`"}`, http.StatusUnprocessableEntity)
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"sha": tagCommit})
				case "POST " + path + "/releases":
					if err := json.NewDecoder(r.Body).Decode(&release); err != nil {
						t.Error(err)
					}
					if release["draft"] != true || release["prerelease"] != channel.prerelease ||
						release["target_commitish"] != commit || release["tag_name"] != tag || release["make_latest"] != "false" {
						t.Errorf("unexpected draft options: %v", release)
					}
					release["id"] = 7
					release["upload_url"] = server.URL + path + "/releases/7/assets{?name,label}"
					w.WriteHeader(http.StatusCreated)
					_ = json.NewEncoder(w).Encode(release)
				case "POST " + path + "/releases/7/assets":
					if r.URL.Query().Get("name") != EnvelopeName {
						t.Error("upload missing envelope name")
					}
					uploaded, _ = io.ReadAll(r.Body)
					release["assets"] = []map[string]any{{"id": 8, "name": EnvelopeName}}
					// The upload reached GitHub but the client did not receive confirmation.
					w.WriteHeader(http.StatusBadGateway)
				case "GET " + path + "/releases/7":
					_ = json.NewEncoder(w).Encode(release)
				case "GET " + path + "/releases/assets/8":
					_, _ = w.Write(uploaded)
				case "POST " + path + "/git/refs":
					var params map[string]string
					_ = json.NewDecoder(r.Body).Decode(&params)
					if params["ref"] != "refs/tags/"+tag || params["sha"] != commit || len(uploaded) == 0 {
						t.Errorf("tag creation before verified upload or with wrong parameters: %v", params)
					}
					tagCommit = commit
					w.WriteHeader(http.StatusCreated)
				case "PATCH " + path + "/releases/7":
					var params map[string]any
					_ = json.NewDecoder(r.Body).Decode(&params)
					if release["draft"] == false {
						if len(params) != 1 || params["make_latest"] != "false" {
							t.Errorf("unexpected update of a published release: %v", params)
						}
						_ = json.NewEncoder(w).Encode(release)
						return
					}
					if params["draft"] != false || params["make_latest"] != channel.latest || tagCommit != commit ||
						!strings.HasSuffix(params["body"].(string), "\n\nNot scanned by VirusTotal") {
						t.Errorf("unexpected finalize options: %v", params)
					}
					release["draft"], release["body"] = false, params["body"]
					_ = json.NewEncoder(w).Encode(release)
				default:
					t.Errorf("unexpected API call %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client.APIBaseURL = server.URL
			if _, err := client.Publish(t.Context(), directory); err == nil || len(writes) != 0 {
				t.Fatalf("attach-only created a release: %v, %v", writes, err)
			}
			if _, err := client.PublishCreatingRelease(t.Context(), directory); err == nil || release["draft"] != true || tagCommit != "" {
				t.Fatalf("uncertain upload exposed partial release: %v, %v", release, err)
			}
			result, err := client.PublishCreatingRelease(t.Context(), directory)
			if err != nil || result.Status != "published" || release["draft"] != false {
				t.Fatalf("standalone retry did not publish: %+v, %v", result, err)
			}
			retry, err := client.PublishCreatingRelease(t.Context(), directory)
			if err != nil || retry.Status != "already-published" || retry.SHA256 != result.SHA256 {
				t.Fatalf("published retry: %+v, %v", retry, err)
			}
			want := []string{"POST " + path + "/releases", "POST " + path + "/releases/7/assets", "POST " + path + "/git/refs", "PATCH " + path + "/releases/7"}
			if channel.neverLatest {
				want = append(want, "PATCH "+path+"/releases/7")
			}
			if !slices.Equal(writes, want) {
				t.Fatalf("writes = %v, want %v", writes, want)
			}
		})
	}
}

func TestPublishStandaloneRejectsUnrelatedDraft(t *testing.T) {
	client, directory, _ := standalonePublishFixture(t, "1.2.3", "v1.2.3")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/game-mod/releases/tags/v1.2.3":
			http.NotFound(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/game-mod/releases":
			_, _ = io.WriteString(w, `[{"id":7,"tag_name":"v1.2.3","draft":true,"body":"Existing product draft"}]`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client.APIBaseURL = server.URL
	if _, err := client.PublishCreatingRelease(t.Context(), directory); err == nil || !strings.Contains(err.Error(), "conflicting draft") {
		t.Fatalf("accepted unrelated draft: %v", err)
	}
}

func TestPublishRejectsCISnapshot(t *testing.T) {
	client, directory, _ := standalonePublishFixture(t, "1.2.3-snapshot.gaaaaaaaaaaaa", "ci-"+strings.Repeat("a", 40))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("snapshot hit GitHub: %s %s", r.Method, r.URL)
		http.NotFound(w, r)
	}))
	defer server.Close()
	client.APIBaseURL = server.URL
	if _, err := client.PublishCreatingRelease(t.Context(), directory); err == nil || !strings.Contains(err.Error(), "CI snapshots") {
		t.Fatalf("accepted snapshot publication: %v", err)
	}
}

func TestScanNotes(t *testing.T) {
	directory, sha := t.TempDir(), strings.Repeat("a", 64)
	data := []byte(`{"provider":"virustotal","records":[{"report":{"state":"clean","artifactSha256":"` + sha + `","reportTimestamp":"2026-12-29T10:00:00Z","engines":70}}]}`)
	if err := os.WriteFile(filepath.Join(directory, "scan.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	root := manifest.ReleaseRoot{
		Artifacts: []manifest.ReleaseArtifact{{PackageID: "test.one", Version: "1.0.0", Asset: "one.zip", ArchiveSHA256: sha}},
		Security: &manifest.ReleaseSecurity{ScanAttestations: []manifest.ScanAttestation{{Provider: "virustotal", ReportAsset: "scan.json",
			ReportSHA256: manifest.SHA256(data), ReportSize: int64(len(data)), CoversArtifacts: []string{"one.zip"}}}},
	}
	const line = "VirusTotal: 0 of 70 engines flag this package (scanned 2026-12-29) https://www.virustotal.com/gui/file/"
	if notes, err := scanNotes(directory, root); err != nil || notes != line+sha {
		t.Fatalf("one package: %q, %v", notes, err)
	}
	root.Artifacts = append(root.Artifacts, manifest.ReleaseArtifact{PackageID: "test.two", Version: "2.0.0", Asset: "two.zip"})
	want := "- test.one 1.0.0: " + line + sha + "\n- test.two 2.0.0: Not scanned by VirusTotal"
	if notes, err := scanNotes(directory, root); err != nil || notes != want {
		t.Fatalf("two packages: %q, %v", notes, err)
	}
}
