package github

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

func TestAttestedCommitArtifactAndLockedReinstall(t *testing.T) {
	for _, tc := range []struct {
		name, requested string
		expired, tamper bool
		unattested      bool
		want            string
	}{
		{name: "valid", requested: strings.Repeat("a", 40)},
		{name: "commit mismatch", requested: strings.Repeat("b", 40), want: "commit differs"},
		{name: "expired", requested: strings.Repeat("a", 40), expired: true, want: "expired"},
		{name: "tampered", requested: strings.Repeat("a", 40), tamper: true, want: "size or SHA-256"},
		{name: "unattested", requested: strings.Repeat("a", 40), unattested: true, want: "no GitHub attestation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			tag := "ci-" + tc.requested
			f.attest("1.2.3", tag, false, "dedicated")
			if tc.tamper {
				f.change(tag, "dedicated.zip", flip)
			}
			if tc.unattested {
				f.change(tag, fedrelease.AttestationName, drop)
			}
			envelope := f.files[f.releases[tag].Assets[0].ID]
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
					w.Write(envelope)
				default:
					t.Errorf("unexpected request %s", r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client := &Client{APIBaseURL: server.URL, Trust: f.trust()}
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
