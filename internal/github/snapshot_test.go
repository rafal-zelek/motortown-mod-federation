package github

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

func TestSignedCommitArtifactAndLockedReinstall(t *testing.T) {
	for _, tc := range []struct {
		name, requested string
		expired, tamper bool
		want            string
	}{
		{name: "valid", requested: strings.Repeat("a", 40)},
		{name: "signed commit mismatch", requested: strings.Repeat("b", 40), want: "commit differs"},
		{name: "expired", requested: strings.Repeat("a", 40), expired: true, want: "expired"},
		{name: "tampered", requested: strings.Repeat("a", 40), tamper: true, want: "signed size or SHA-256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tag := "ci-" + tc.requested
			f.sign("1.2.3", tag, false, "dedicated")
			var envelope bytes.Buffer
			zw := zip.NewWriter(&envelope)
			for _, a := range f.releases[tag].Assets {
				data := append([]byte(nil), f.files[a.ID]...)
				if tc.tamper && a.Name == "dedicated.zip" {
					data[0] ^= 1
				}
				w, err := zw.Create(a.Name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = w.Write(data); err != nil {
					t.Fatal(err)
				}
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			var selectedID atomic.Int64
			selectedID.Store(42)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/acme/game-mod/actions/artifacts":
					if r.URL.Query().Get("name") != "mtmod-federation-"+tc.requested {
						t.Error("incorrect artifact discovery name")
					}
					artifacts := []any{map[string]any{"id": selectedID.Load(), "name": "mtmod-federation-" + tc.requested, "expired": tc.expired, "workflow_run": map[string]string{"head_sha": tc.requested}}}
					if selectedID.Load() == 43 {
						artifacts = append(artifacts, map[string]any{"id": 42, "name": "mtmod-federation-" + tc.requested, "expired": true, "workflow_run": map[string]string{"head_sha": tc.requested}})
					}
					json.NewEncoder(w).Encode(map[string]any{"artifacts": artifacts})
				case "/repos/acme/game-mod/actions/artifacts/42/zip", "/repos/acme/game-mod/actions/artifacts/43/zip":
					w.Write(envelope.Bytes())
				default:
					t.Errorf("unexpected request %s", r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client := &Client{APIBaseURL: server.URL, Keyring: f.keyring}
			source := resolver.SourceSelector{RepositoryURL: fixtureRepository, PackagePath: "dedicated", Selector: tc.requested}
			result, err := client.Resolve(t.Context(), source, manifest.Target{})
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					if result != nil {
						result.Close()
					}
					t.Fatalf("want %q got %v", tc.want, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer result.Close()
			if result.Package.Version != "1.2.3" || result.ArchiveURL != fixtureRepository+"/actions/artifacts/42" {
				t.Fatalf("bad result %+v", result)
			}
			selectedID.Store(43)
			source.Selector = "1.2.3"
			again, err := client.ResolveTag(t.Context(), source, tag)
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			if again.RootSHA256 != result.RootSHA256 || again.ArchiveURL != fixtureRepository+"/actions/artifacts/43" {
				t.Fatal("locked identity changed")
			}
		})
	}
}

func TestCommitSelectorRequiresFullSHA(t *testing.T) {
	for _, value := range []string{strings.Repeat("a", 40), "abc1234", strings.Repeat("A", 40)} {
		_, err := resolver.ParseSourceURL(fixtureRepository + "/dedicated@" + value)
		if (err == nil) != (len(value) == 40 && value == strings.ToLower(value)) {
			t.Fatalf("unexpected selector result %q: %v", value, err)
		}
	}
}
