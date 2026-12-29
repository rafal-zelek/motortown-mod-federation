package github

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	fedrelease "github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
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
	onUpload      func()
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
			result := map[string]any{"id": index + 1, "tag_name": tag, "assets": h.assets[tag], "prerelease": h.flagged[tag],
				"upload_url": server.URL + path + "/releases/" + strconv.Itoa(index+1) + "/assets{?name,label}"}
			for name, value := range h.drafts[tag] {
				result[name] = value
			}
			return result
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
		case route == "/releases" && r.Method == http.MethodPost:
			var params map[string]any
			_ = json.NewDecoder(r.Body).Decode(&params)
			tag := params["tag_name"].(string)
			h.tags = append(h.tags, tag)
			h.drafts[tag] = params
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(describe(len(h.tags) - 1))
		case strings.HasPrefix(route, "/releases/tags/"):
			for i, tag := range h.tags {
				if tag == strings.TrimPrefix(route, "/releases/tags/") && h.drafts[tag]["draft"] != true {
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
			if h.onUpload != nil {
				h.onUpload()
			}
			w.WriteHeader(http.StatusCreated)
		case strings.HasPrefix(route, "/releases/"):
			index, _ := strconv.Atoi(strings.TrimPrefix(route, "/releases/"))
			if r.Method == http.MethodPatch {
				var params map[string]any
				_ = json.NewDecoder(r.Body).Decode(&params)
				tag := h.tags[index-1]
				if h.drafts[tag] == nil {
					h.drafts[tag] = map[string]any{}
				}
				for name, value := range params {
					h.drafts[tag][name] = value
				}
			}
			_ = json.NewEncoder(w).Encode(describe(index - 1))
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
	if err := c.checkPublishedHistory(t.Context(), "fixture-token", h.verified(t, next, c), ""); err != nil {
		t.Fatal(err)
	}
	if err := other.checkPublishedHistory(t.Context(), "fixture-token", h.verified(t, next, c), ""); err == nil {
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
	if _, err := c.PublishCreatingRelease(t.Context(), narrow); err == nil || !strings.Contains(err.Error(), "requires version 2.0.0") || len(h.writes) != 2 {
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

// rotate introduces a second active key, which signs all later bundles.
func (h *publishHistory) rotate(t *testing.T) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	h.private = private
	h.keyring.Revision++
	h.keyring.Keys = append(h.keyring.Keys, signing.Key{ID: signing.KeyID(public), PublicKey: public,
		Repository: fixtureRepository, Status: signing.Active, IntroducedRevision: h.keyring.Revision})
}

func TestPublishAcrossKeyRotation(t *testing.T) {
	expired := time.Now().Add(-time.Hour)
	for name, retire := range map[string]func(*signing.Key){
		"revoked": func(key *signing.Key) { key.Status = signing.Revoked },
		"expired": func(key *signing.Key) { key.NotAfter = &expired },
	} {
		t.Run(name, func(t *testing.T) {
			h, c := newPublishHistory(t)
			h.publish(t, c, h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "one"))
			h.rotate(t)
			// Both keys are active: the supplied one signs, the old contract applies.
			h.reject(t, c, h.bundle(t, "1.10.1", "mods-v1.10.1", historyNarrow, "two"), "requires version 2.0.0")
			next := h.bundle(t, "1.11.0", "mods-v1.11.0", historyOldLoader, "two")
			if got := h.verified(t, next, c).Root.Signature.KeyID; got != h.keyring.Keys[1].ID {
				t.Fatalf("signed with %s", got)
			}

			retire(&h.keyring.Keys[0])
			h.keyring.Revision++
			t.Setenv("MOTORTOWN_GITHUB_TOKEN", "fixture-token")
			// Without a valid predecessor there is no contract baseline, but the
			// retired release still bounds versions and witnesses its bytes.
			h.reject(t, c, h.bundle(t, "1.9.0", "mods-v1.9.0", historyOldLoader, "two"), "predates published stable package 1.10.0")
			h.reject(t, c, h.bundle(t, "1.10.0", "rebuild", historyOldLoader, "changed"), "different bytes")
			for version, want := range map[string]string{"1.9.0": "predates", "1.10.0-rc.1": "predates", "1.11.0": ""} {
				tag, err := c.FetchPackageBaseline(t.Context(), fixtureRepository, version, "test.core", "core", filepath.Join(t.TempDir(), "baseline"))
				if tag != "" || (err != nil) != (want != "") || err != nil && !strings.Contains(err.Error(), want) {
					t.Fatalf("package baseline for %s = %q, %v", version, tag, err)
				}
			}
			baseline := filepath.Join(t.TempDir(), "baseline")
			if tag, err := c.FetchBaseline(t.Context(), fixtureRepository, "mods-v", "1.11.0", baseline); err != nil || tag != "" {
				t.Fatalf("baseline = %q, %v", tag, err)
			}
			h.publish(t, c, next)
			// The next contract baseline is the newest validly signed release.
			h.reject(t, c, h.bundle(t, "1.12.0", "mods-v1.12.0", historyNarrow, "three"), "requires version 2.0.0")
			if tag, err := c.FetchBaseline(t.Context(), fixtureRepository, "mods-v", "1.12.0", baseline); err != nil || tag != "mods-v1.11.0" {
				t.Fatalf("baseline = %q, %v", tag, err)
			}
			h.publish(t, c, h.bundle(t, "1.12.0", "mods-v1.12.0", historyOldLoader, "three"))
		})
	}
}

func TestPublishRejectsRetiredKeyAndUnknownPredecessor(t *testing.T) {
	h, c := newPublishHistory(t)
	h.publish(t, c, h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "one"))
	old := h.bundle(t, "1.11.0", "mods-v1.11.0", historyOldLoader, "two")
	h.rotate(t)
	h.keyring.Keys[0].Status = signing.Revoked
	// The tolerance covers history only, never the release being published.
	h.reject(t, c, old, "release signing key is revoked")
	next := h.bundle(t, "1.12.0", "mods-v1.12.0", historyOldLoader, "three")
	// An invalid signature under the revoked key is not a witness of anything.
	envelope := h.files[1001]
	h.files[1001] = replaceSignature(t, envelope)
	h.reject(t, c, next, "signature verification failed")
	h.files[1001] = envelope
	h.keyring.Keys = h.keyring.Keys[1:]
	h.reject(t, c, next, "unknown signing key")
}

func replaceSignature(t *testing.T, envelope []byte) []byte {
	t.Helper()
	source, err := zip.NewReader(bytes.NewReader(envelope), int64(len(envelope)))
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	for _, member := range source.File {
		if member.Name != signatureAsset {
			if err := writer.Copy(member); err != nil {
				t.Fatal(err)
			}
			continue
		}
		file, err := writer.CreateHeader(&zip.FileHeader{Name: member.Name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(make([]byte, ed25519.SignatureSize)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestPackageBaselineIgnoresTagNaming(t *testing.T) {
	h, c := newPublishHistory(t)
	h.publish(t, c, h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "one"))
	h.publish(t, c, h.bundle(t, "1.11.0-rc.1", "mods-v1.11.0-rc.1", historyOldLoader, "two"))
	fetch := func(version string) (string, error) {
		return c.FetchPackageBaseline(t.Context(), fixtureRepository, version, "test.core", "core", filepath.Join(t.TempDir(), "baseline"))
	}
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "fixture-token")
	if tag, err := fetch("1.11.0"); err != nil || tag != "mods-v1.10.0" {
		t.Fatalf("baseline = %q, %v", tag, err)
	}
	if _, err := fetch("1.9.0"); err == nil || !strings.Contains(err.Error(), "predates published stable package") {
		t.Fatalf("older candidate: %v", err)
	}
}

// compete makes another signed release appear once the candidate is uploaded.
func (h *publishHistory) compete(t *testing.T, c *Client, directory string) {
	t.Helper()
	root := h.verified(t, directory, c).Root
	file, _, err := createEnvelope(directory, root)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file)
	h.files[500], err = os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	h.onUpload = func() { h.assets[root.Tag] = []asset{{ID: 500, Name: EnvelopeName}} }
}

func TestPublishRechecksHistoryAfterUpload(t *testing.T) {
	h, c := newPublishHistory(t)
	h.publish(t, c, h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "one"))
	h.compete(t, c, h.bundle(t, "1.11.0", "competitor", historyOldLoader, "theirs"))
	directory := h.bundle(t, "1.11.0", "mods-v1.11.0", historyOldLoader, "ours")
	h.tags = h.tags[:len(h.tags)-1]
	_, err := c.PublishCreatingRelease(t.Context(), directory)
	if err == nil || !strings.Contains(err.Error(), "different bytes") || !strings.Contains(err.Error(), "left unpublished") {
		t.Fatalf("competing release: %v", err)
	}
	if h.drafts["mods-v1.11.0"]["draft"] != true || len(h.assets["mods-v1.11.0"]) != 1 {
		t.Fatalf("draft state: %v, %v", h.drafts, h.assets)
	}
	// Resuming the draft does not get around the conflict.
	writes := len(h.writes)
	if _, err := c.PublishCreatingRelease(t.Context(), directory); err == nil || !strings.Contains(err.Error(), "different bytes") || len(h.writes) != writes {
		t.Fatalf("resumed draft: %v, writes %v", err, h.writes)
	}
	// Its own draft and envelope do not fail the check.
	h.onUpload = nil
	next := h.bundle(t, "1.12.0", "mods-v1.12.0", historyOldLoader, "next")
	h.tags = h.tags[:len(h.tags)-1]
	if result, err := c.PublishCreatingRelease(t.Context(), next); err != nil || result.Status != "published" || h.drafts["mods-v1.12.0"]["draft"] != false {
		t.Fatalf("uncontested draft: %+v, %v", result, err)
	}
}

func TestPublishReportsConflictOnSharedRelease(t *testing.T) {
	h, c := newPublishHistory(t)
	h.compete(t, c, h.bundle(t, "1.10.0", "competitor", historyOldLoader, "theirs"))
	_, err := c.Publish(t.Context(), h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "ours"))
	if err == nil || !strings.Contains(err.Error(), "different bytes") || !strings.Contains(err.Error(), "already attached") {
		t.Fatalf("competing release: %v", err)
	}
}

// tags of the federation- namespace are signed releases even before their
// assets exist, so the default publish mode must be able to fill an empty one.
func TestPublishFillsEmptyFederationRelease(t *testing.T) {
	h, c := newPublishHistory(t)
	// An author's placeholders, one of them with unrelated assets only.
	h.tags = append(h.tags, "federation-v9.0.0", "federation-v0.1.0")
	h.assets["federation-v0.1.0"] = []asset{{ID: 700, Name: "companion.zip"}}
	first := h.bundle(t, "1.10.0", "federation-v1.10.0", historyOldLoader, "one")
	if result := h.publish(t, c, first); result.Status != "published" {
		t.Fatalf("first release: %+v", result)
	}
	// The target's own Release may already carry unrelated assets.
	next := h.bundle(t, "1.11.0", "federation-v1.11.0", historyOldLoader, "two")
	h.assets["federation-v1.11.0"] = []asset{{ID: 701, Name: "companion.zip"}}
	if result := h.publish(t, c, next); result.Status != "published" || h.uploads != 2 {
		t.Fatalf("shared release: %+v, uploads %d", result, h.uploads)
	}
	// Signed history is still enforced, and so is the envelope already there.
	h.reject(t, c, h.bundle(t, "1.12.0", "federation-v1.12.0", historyNarrow, "three"), "requires version 2.0.0")
	h.reject(t, c, h.bundle(t, "1.11.0", "federation-v1.11.0", historyOldLoader, "changed"), "different bytes")

	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "fixture-token")
	// Bundling compares with the same history before anything is published.
	tag, err := c.FetchPackageBaseline(t.Context(), fixtureRepository, "1.12.0", "test.core", "core", filepath.Join(t.TempDir(), "package"))
	if err != nil || tag != "federation-v1.11.0" {
		t.Fatalf("package baseline = %q, %v", tag, err)
	}
	// Product tags still bound the candidate version, empty or not, so the
	// higher placeholder is renamed before asking for a product baseline.
	h.tags[0] = "federation-v1.11.5"
	tag, err = c.FetchBaseline(t.Context(), fixtureRepository, "federation-v", "1.12.0", filepath.Join(t.TempDir(), "product"))
	if err != nil || tag != "federation-v1.11.0" {
		t.Fatalf("baseline = %q, %v", tag, err)
	}
}

func TestPublishFailsClosedOnUnreadableSignedAssets(t *testing.T) {
	for name, assets := range map[string][]asset{
		"root only":      {{ID: 700, Name: manifestAsset}},
		"signature only": {{ID: 701, Name: signatureAsset}},
		"invalid pair":   {{ID: 700, Name: manifestAsset}, {ID: 701, Name: signatureAsset}},
		"envelope":       {{ID: 700, Name: EnvelopeName}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, own := range []bool{false, true} {
				// A broken envelope on the target is a different envelope,
				// which the comparison with the candidate rejects.
				if own && name == "envelope" {
					continue
				}
				h, c := newPublishHistory(t)
				h.files[700], h.files[701] = []byte("not a root"), make([]byte, ed25519.SignatureSize)
				next := h.bundle(t, "1.11.0", "federation-v1.11.0", historyOldLoader, "two")
				broken := "federation-v1.11.0"
				if !own {
					broken = "federation-v1.0.0"
					h.tags = append(h.tags, broken)
				}
				h.assets[broken] = assets
				h.reject(t, c, next, "baseline "+broken)
			}
		})
	}
}

func TestFetchBaselineIgnoresUnsignedPrereleaseFlag(t *testing.T) {
	h, c := newPublishHistory(t)
	h.publish(t, c, h.bundle(t, "1.10.0", "mods-v1.10.0", historyOldLoader, "one"))
	// Anyone with write access can flip this flag; the signed root says stable.
	h.flagged = map[string]bool{"mods-v1.10.0": true}
	t.Setenv("MOTORTOWN_GITHUB_TOKEN", "fixture-token")
	baseline := filepath.Join(t.TempDir(), "baseline")
	if _, err := c.FetchBaseline(t.Context(), fixtureRepository, "mods-v", "1.9.0", baseline); err == nil || !strings.Contains(err.Error(), "predates published release") {
		t.Fatalf("older candidate: %v", err)
	}
	if tag, err := c.FetchBaseline(t.Context(), fixtureRepository, "mods-v", "1.11.0", baseline); err != nil || tag != "mods-v1.10.0" {
		t.Fatalf("baseline = %q, %v", tag, err)
	}
}
