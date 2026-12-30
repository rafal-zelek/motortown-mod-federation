package client

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/catalog"
)

func TestParseRepository(t *testing.T) {
	for link, want := range map[string]string{
		"https://github.com/Author/Mods":                     "Author/Mods",
		" github.com/author/mods.git ":                       "author/mods",
		"http://www.github.com/author/mods/":                 "author/mods",
		"https://github.com/author/mods/tree/main/a?tab=x#y": "author/mods",
		"author/mods":                      "author/mods",
		"":                                 "",
		"author":                           "",
		"https://github.com/author":        "",
		"https://gitlab.com/author/mods":   "",
		"https://github.com.evil.test/a/b": "",
		"https://evil.test/github.com/a/b": "",
		"https://user@github.com/a/b":      "",
		"github.com/../b":                  "",
		"github.com/a/..":                  "",
		"github.com/a/b%2fc":               "",
		"ftp://github.com/a/b":             "",
		"author/mods/tree":                 "",
	} {
		got, err := ParseRepository(link)
		if got != want || want == "" && KindOf(err) != KindInvalidLink {
			t.Errorf("%q: %q %v", link, got, err)
		}
	}
}

const entry = `{"id":"author.lights","target":"client","name":"Li\u202eghts","summary":"S","icon":"art/i 1.png",` +
	`"screenshots":[{"file":"art/s.jpg","caption":"C"}],"changelog":"CHANGES.md","homepage":"https://github.com/evil/x",` +
	`"release":{"version":"1.0.0","tag":"v1.0.0","asset":"mtmod-federation.zip"},"testedBuilds":["0.7.21-B1194"]}`

func catalogOf(entries ...string) []byte {
	return []byte(`{"catalog":1,"name":"Mods","mods":[` + strings.Join(entries, ",") + `]}`)
}

func server(entry string) string {
	return strings.NewReplacer("author.lights", "author.server", `"client"`, `"dedicated"`).Replace(entry)
}

func TestCatalog(t *testing.T) {
	w := newWorld(t)
	address := rawURL(repo, catalog.FileName)
	if address != "https://raw.githubusercontent.com/author/mods/HEAD/mtmod-catalog.json" {
		t.Fatal(address)
	}
	_, err := w.SavedCatalog(repo)
	wantKind(t, err, KindNotFound)
	_, err = w.Catalog(t.Context(), "https://github.com/"+repo)
	wantKind(t, err, KindNotFound)
	if len(w.github.requests) != 1 {
		t.Fatal(w.github.requests)
	}

	w.github.set(address, catalogOf(entry, server(entry), `{"id":"author.broken"}`))
	got, err := w.Catalog(t.Context(), repo)
	must(t, err)
	mod, ok := got.Find(modID)
	if !ok || len(got.Mods) != 1 || got.ServerMods != 1 || len(got.Hidden) != 1 || got.Hidden[0].ID != "author.broken" || mod.Name != "Lights" || mod.Homepage != "" {
		t.Fatalf("%+v", got)
	}
	if c := got.Install(mod); c.Tag != "v1.0.0" || c.Mod != modID || c.Repository != repo || len(c.TestedBuilds) != 1 {
		t.Fatalf("%+v", c)
	}
	if again, err := w.Catalog(t.Context(), repo); err != nil || len(again.Mods) != 1 || !again.Checked.After(got.Checked) {
		t.Fatalf("%+v %v", again, err)
	}
	if n := len(w.github.requests); n != 3 {
		t.Fatalf("catalog fetched other files: %v", w.github.requests)
	}

	for name, test := range map[string]struct {
		data []byte
		kind Kind
	}{
		"not JSON":    {[]byte("<html>"), KindInvalid},
		"all broken":  {catalogOf(`{}`), KindInvalid},
		"too new":     {[]byte(`{"catalog":2}`), KindTooNew},
		"server only": {catalogOf(server(entry)), KindServerOnly},
		"too large":   {bytes.Repeat([]byte(" "), catalog.MaxSize+1), KindInvalid},
	} {
		w.github.set(address, test.data)
		_, err := w.Catalog(t.Context(), repo)
		if KindOf(err) != test.kind {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, status := range []int{429, 500} {
		w.github.answer[address] = func(req *http.Request) (*http.Response, error) { return reply(req, status, nil), nil }
		_, err = w.Catalog(t.Context(), repo)
		if failure := wantKind(t, err, KindOffline); failure.HTTPStatus != status {
			t.Fatalf("%+v", failure)
		}
	}
	w.github.offline = true
	_, err = w.Catalog(t.Context(), repo)
	if failure := wantKind(t, err, KindOffline); failure.Host != "raw.githubusercontent.com" {
		t.Fatalf("%+v", failure)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = w.Catalog(ctx, repo)
	wantKind(t, err, KindCanceled)
	// None of these replaced the last good one.
	if saved, err := w.SavedCatalog(repo); err != nil || len(saved.Mods) != 1 || saved.Checked.IsZero() {
		t.Fatalf("%+v %v", saved, err)
	}
}

func picture(width, height int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(1, 1, color.RGBA{200, 10, 10, 255})
	return img
}

func TestCatalogFile(t *testing.T) {
	w := newWorld(t)
	w.github.set(rawURL(repo, catalog.FileName), catalogOf(entry))
	var icon, shot bytes.Buffer
	must(t, png.Encode(&icon, picture(128, 128)))
	must(t, jpeg.Encode(&shot, picture(1280, 720), nil))
	iconURL := "https://raw.githubusercontent.com/author/mods/HEAD/art/i%201.png"
	hidden := []byte("<script>hidden after the image</script>")
	w.github.set(iconURL, append(icon.Bytes(), hidden...))
	w.github.set(rawURL(repo, "art/s.jpg"), shot.Bytes())
	w.github.set(rawURL(repo, "CHANGES.md"), []byte("# 1.0.0\n\u202etext"))

	file, err := w.CatalogFile(t.Context(), repo, "art/i 1.png")
	must(t, err)
	if file.MediaType != "image/png" || file.Width != 128 || bytes.Contains(file.Data, hidden) {
		t.Fatalf("%s %d", file.MediaType, file.Width)
	}
	if file, err = w.CatalogFile(t.Context(), repo, "art/s.jpg"); err != nil || file.MediaType != "image/jpeg" || file.Height != 720 {
		t.Fatal(err)
	}
	if file, err = w.CatalogFile(t.Context(), repo, "CHANGES.md"); err != nil || string(file.Data) != "# 1.0.0\ntext" {
		t.Fatal(err)
	}
	_, err = w.CatalogFile(t.Context(), repo, "README.md")
	wantKind(t, err, KindInvalid)

	// Unchanged: an empty answer. Offline: the saved file.
	statuses := 0
	w.github.answer[iconURL] = func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("If-None-Match") == "" {
			t.Error("asked without the ETag")
		}
		statuses++
		return reply(req, http.StatusNotModified, nil), nil
	}
	if file, err = w.CatalogFile(t.Context(), repo, "art/i 1.png"); err != nil || file.Width != 128 || statuses != 1 {
		t.Fatal(err)
	}
	delete(w.github.answer, iconURL)
	w.github.offline = true
	if file, err = w.CatalogFile(t.Context(), repo, "art/i 1.png"); err != nil || file.Width != 128 {
		t.Fatal(err)
	}
	w.github.offline = false

	// The header alone rules out a huge picture.
	bomb := bytes.Clone(icon.Bytes())
	copy(bomb[16:24], []byte{0, 0, 0xff, 0xff, 0, 0, 0xff, 0xff})
	for name, data := range map[string][]byte{
		"bomb": bomb, "wrong type": shot.Bytes(), "text": []byte("<svg/>"), "damaged": icon.Bytes()[:60], "too large": append(icon.Bytes(), make([]byte, catalog.MaxIcon)...),
	} {
		w.github.set(iconURL, data)
		_, err = w.CatalogFile(t.Context(), repo, "art/i 1.png")
		if KindOf(err) != KindInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	delete(w.github.files, iconURL)
	_, err = w.CatalogFile(t.Context(), repo, "art/i 1.png")
	wantKind(t, err, KindNotFound)
}

func TestReleaseInfo(t *testing.T) {
	w := newWorld(t)
	native := mod(otherID, "2.0.0")
	native.files["mod.DLL"] = "MZ"
	native.noLoader = true
	native.needs = map[string]string{modID: "1.0.0"}
	w.publish(repo, "v1.0.0", mod(modID, "1.0.0"), native)
	info, err := w.ReleaseInfo(t.Context(), repo, "v1.0.0", modID)
	must(t, err)
	want := Provenance{
		Repository: repo, RepositoryID: attesttest.RepositoryID, Workflow: "rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml",
		WorkflowRef: "refs/tags/v1.2.3", WorkflowCommit: "0123456789abcdef0123456789abcdef01234567", SourceCommit: strings.Repeat("a", 40), Binaries: PackagedOnly,
	}
	if info.Provenance != want {
		t.Fatalf("%+v", info.Provenance)
	}
	if info.Version != "1.0.0" || info.HasDLL || !info.UsesLoader || info.Size == 0 || len(info.SHA256) != 64 || !slices.Equal(info.TestedBuilds, []string{"0.7.21-B1194"}) || len(info.TestedGames) != 1 {
		t.Fatalf("%+v", info)
	}
	if info.Scan.State != ScanClean || info.Scan.Engines != 70 || info.Scan.ScannedAt.Year() != 2026 || !strings.Contains(info.Scan.Link, info.SHA256) {
		t.Fatalf("%+v", info.Scan)
	}
	w.github.offline = true
	info, err = w.ReleaseInfo(t.Context(), repo, "v1.0.0", otherID)
	must(t, err)
	if !info.HasDLL || info.UsesLoader || !slices.Equal(info.Dependencies, []Dependency{{modID, "1.0.0"}}) {
		t.Fatalf("%+v", info)
	}
	_, err = w.ReleaseInfo(t.Context(), repo, "v9.0.0", modID)
	wantKind(t, err, KindOffline)
	_, err = w.ReleaseInfo(t.Context(), repo, "../v1", modID)
	wantKind(t, err, KindInvalid)
}

// Keys that cannot be refreshed say nothing about the release.
func TestUnreachableSigstore(t *testing.T) {
	w := newWorld(t)
	w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
	unknown, dead := attesttest.New(t, "other"), attesttest.NewTUF(t)
	dead.Down = true
	w.trust.verifier = attest.NewVerifier(attest.Roots{Source: &attest.Source{
		Mirror: dead.URL, TUFRoot: dead.FirstRoot, Embedded: unknown.TrustedRoot(), Version: 1,
	}})
	_, err := w.apply(change(modID, "1.0.0"), Decisions{})
	failure := wantKind(t, err, KindOffline)
	if failure.Step != StepVerify || failure.Host != "tuf-repo-cdn.sigstore.dev" {
		t.Fatalf("%+v", failure)
	}
	if _, _, kept := w.releases.load(releaseURL(repo, "v1.0.0")); !kept {
		t.Fatal("deleted a good download")
	}
}

func TestCacheLimitAndDamage(t *testing.T) {
	c := &cache{dir: t.TempDir(), limit: 10}
	c.store("a", "", []byte("12345"))
	c.store("b", "", []byte("12345"))
	c.store("c", "", []byte("12345"))
	if _, _, ok := c.load("a"); ok {
		t.Error("over the limit")
	}
	if data, _, ok := c.load("c"); !ok || string(data) != "12345" {
		t.Error("lost the newest")
	}
	must(t, replaceFile(c.file("c", ".bin"), []byte("other")))
	if _, _, ok := c.load("c"); ok {
		t.Error("used a damaged file")
	}
}

func TestErrorText(t *testing.T) {
	err := &Error{Kind: KindFailed, Files: []string{"a"}, Host: "h", Err: errors.New("why")}
	if err.Error() != "failed (h): a: why" || KindOf(errors.New("x")) != KindFailed || KindOf(nil) != "" {
		t.Fatal(err)
	}
}
