package github

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

const (
	historyOldLoader  = ">=1.0.0 <2.0.0"
	historyWideLoader = ">=1.0.0 <3.0.0"
	historyNarrow     = ">=1.5.0 <2.0.0"
)

// publishHistory is a fake GitHub repository that keeps what gets published.
type publishHistory struct {
	*fixture
	work          string
	tags          []string
	assets        map[string][]asset
	drafts        map[string]map[string]any
	uploads       int
	writes        []string
	historyStatus int
	flagged       map[string]bool
}

func newPublishHistory(t *testing.T) (*publishHistory, *Client) {
	t.Helper()
	h := &publishHistory{fixture: newFixture(t), work: t.TempDir(), assets: map[string][]asset{}, drafts: map[string]map[string]any{}}
	h.commit = strings.Repeat("a", 40)
	t.Setenv("GH_TOKEN", "fixture-token")
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "")
	const path = "/repos/acme/game-mod"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Errorf("missing publishing token for %s", r.URL)
		}
		if r.Method != http.MethodGet {
			h.writes = append(h.writes, r.Method+" "+r.URL.Path)
		}
		describe := func(index int) map[string]any {
			tag := h.tags[index]
			return map[string]any{"id": index + 1, "tag_name": tag, "assets": h.assets[tag], "prerelease": h.flagged[tag],
				"upload_url": server.URL + path + "/releases/" + strconv.Itoa(index+1) + "/assets{?name,label}"}
		}
		route := strings.TrimPrefix(r.URL.Path, path)
		switch {
		case route == "/releases" && r.Method == http.MethodGet:
			if h.historyStatus != 0 {
				w.WriteHeader(h.historyStatus)
				return
			}
			list := []map[string]any{}
			for i := range h.tags {
				list = append(list, describe(i))
			}
			_ = json.NewEncoder(w).Encode(list)
		case strings.HasPrefix(route, "/releases/tags/"):
			for i, tag := range h.tags {
				if tag == strings.TrimPrefix(route, "/releases/tags/") {
					_ = json.NewEncoder(w).Encode(describe(i))
					return
				}
			}
			http.NotFound(w, r)
		case strings.HasPrefix(route, "/releases/assets/"):
			id, _ := strconv.ParseInt(strings.TrimPrefix(route, "/releases/assets/"), 10, 64)
			_, _ = w.Write(h.files[id])
		case strings.HasPrefix(route, "/releases/") && strings.HasSuffix(route, "/assets") && r.Method == http.MethodPost:
			index, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(route, "/releases/"), "/assets"))
			h.uploads++
			id := int64(1000 + h.uploads)
			h.files[id], _ = io.ReadAll(r.Body)
			tag := h.tags[index-1]
			h.assets[tag] = append(h.assets[tag], asset{ID: id, Name: EnvelopeName})
			w.WriteHeader(http.StatusCreated)
		case strings.HasPrefix(route, "/commits/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": h.commit})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return h, &Client{APIBaseURL: server.URL, Keyring: h.keyring}
}

// bundle builds a signed release offline, without any previous-release check,
// and prepares the existing empty GitHub Release that will carry it.
func (h *publishHistory) bundle(t *testing.T, version, tag, loaderRange, payload string) string {
	t.Helper()
	work, err := os.MkdirTemp(h.work, "bundle-")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := json.Marshal(h.keyring)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(work, "dist")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	recipe := strings.Replace(baselineRecipe, "[[packages.manifest.managed_paths]]",
		"[packages.manifest.engine]\nmod_loader = \""+loaderRange+"\"\n[[packages.manifest.managed_paths]]", 1)
	for name, data := range map[string][]byte{
		"dist/file.txt": []byte(payload), "trusted.json": ring,
		"creator-release.toml": []byte(recipe), "seed": h.private.Seed(),
	} {
		if err := os.WriteFile(filepath.Join(work, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := filepath.Join(work, "seed")
	spec, cleanup, err := fedrelease.LoadCreatorRecipe(filepath.Join(work, "creator-release.toml"), input, fedrelease.RecipeOptions{
		Version: version, Tag: tag, Commit: h.commit, KeyFile: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	directory := filepath.Join(work, "release")
	if _, err := fedrelease.Bundle(t.Context(), spec.RecipeInputDir(), spec, fedrelease.BundleOptions{OutputDir: directory, KeyFile: key}); err != nil {
		t.Fatal(err)
	}
	for _, existing := range h.tags {
		if existing == tag {
			return directory
		}
	}
	h.tags = append(h.tags, tag)
	return directory
}

func (h *publishHistory) publish(t *testing.T, c *Client, directory string) PublishResult {
	t.Helper()
	result, err := c.Publish(t.Context(), directory)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func (h *publishHistory) reject(t *testing.T, c *Client, directory, contains string) {
	t.Helper()
	writes := len(h.writes)
	if _, err := c.Publish(t.Context(), directory); err == nil || !strings.Contains(err.Error(), contains) {
		t.Fatalf("expected %q, got %v", contains, err)
	}
	if len(h.writes) != writes {
		t.Fatalf("rejected publish wrote to GitHub: %v", h.writes[writes:])
	}
}

func TestPublishFirstReleaseAndIdenticalRetry(t *testing.T) {
	h, c := newPublishHistory(t)
	directory := h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "one")
	first := h.publish(t, c, directory)
	if first.Status != "published" || h.uploads != 1 {
		t.Fatalf("first release: %+v, uploads %d", first, h.uploads)
	}
	// An identical retry changes nothing and does not depend on the history.
	h.historyStatus = http.StatusInternalServerError
	second := h.publish(t, c, directory)
	if second.Status != "already-published" || second.SHA256 != first.SHA256 || h.uploads != 1 {
		t.Fatalf("retry: %+v, uploads %d", second, h.uploads)
	}
}

func TestPublishFailsClosedWithoutVerifiedPredecessor(t *testing.T) {
	h, c := newPublishHistory(t)
	h.publish(t, c, h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "one"))
	next := h.bundle(t, "1.11.0", "mods-v1.11.0", historyOldLoader, "two")
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusInternalServerError} {
		h.historyStatus = status
		h.reject(t, c, next, "read published release history")
	}
	h.historyStatus = 0
	envelope := h.files[1001]
	h.files[1001] = []byte("not a ZIP")
	h.reject(t, c, next, "baseline mods-v1.10.0")
	h.files[1001] = envelope
	// Authentic bytes from a publisher that is not trusted here.
	foreign := newFixture(t)
	other := *c
	other.Keyring = foreign.keyring
	if err := c.checkPublishedHistory(t.Context(), "fixture-token", h.verified(t, next, c)); err != nil {
		t.Fatal(err)
	}
	if err := other.checkPublishedHistory(t.Context(), "fixture-token", h.verified(t, next, c)); err == nil {
		t.Fatal("accepted a predecessor with an untrusted signature")
	}
	h.publish(t, c, next)
}

func (h *publishHistory) verified(t *testing.T, directory string, c *Client) fedrelease.Verified {
	t.Helper()
	result, err := fedrelease.Verify(filepath.Join(directory, fedrelease.RootName), c.Keyring)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPublishEnforcesContractVersioning(t *testing.T) {
	h, c := newPublishHistory(t)
	h.publish(t, c, h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "one"))
	// Widening needs at least a minor bump, narrowing needs a major one.
	h.reject(t, c, h.bundle(t, "1.10.1", "mods-v1.10.1", historyWideLoader, "two"), "requires version 1.11.0")
	h.reject(t, c, h.bundle(t, "1.11.0", "mods-v1.11.0", historyNarrow, "two"), "requires version 2.0.0")
	// The draft-creating path must reject before creating anything.
	narrow := h.bundle(t, "1.12.0", "mods-v1.12.0", historyNarrow, "two")
	h.tags = h.tags[:len(h.tags)-1]
	if _, err := c.PublishCreatingRelease(t.Context(), narrow); err == nil || !strings.Contains(err.Error(), "requires version 2.0.0") || len(h.writes) != 1 {
		t.Fatalf("create release: %v, writes %v", err, h.writes)
	}
	// The rejected tags above still exist as empty GitHub Releases.
	h.publish(t, c, h.bundle(t, "1.11.0", "mods-v1.11.0", historyWideLoader, "two"))
	h.publish(t, c, h.bundle(t, "2.0.0", "mods-v2.0.0", historyNarrow, "three"))
	if h.uploads != 3 {
		t.Fatalf("uploads: %d", h.uploads)
	}
}

func TestPublishRejectsChangedBytesUnderPublishedVersion(t *testing.T) {
	for _, version := range []string{"1.10.0", "1.10.0-rc.1"} {
		t.Run(version, func(t *testing.T) {
			h, c := newPublishHistory(t)
			h.publish(t, c, h.bundle(t, version, "mods-v"+version, historyOldLoader, "one"))
			h.reject(t, c, h.bundle(t, version, "rebuild-1", historyOldLoader, "changed"), "different bytes")
			// The same package bytes may be carried by another product release.
			h.publish(t, c, h.bundle(t, version, "rebuild-2", historyOldLoader, "one"))
		})
	}
}

func TestPublishIgnoresUnsignedPrereleaseFlag(t *testing.T) {
	h, c := newPublishHistory(t)
	h.publish(t, c, h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "one"))
	// Anyone with write access can flip this flag; the signed root says stable.
	h.flagged = map[string]bool{"mods-v1.10.0": true}
	h.reject(t, c, h.bundle(t, "1.9.0", "mods-v1.9.0", historyNarrow, "two"), "predates published stable package")
}
