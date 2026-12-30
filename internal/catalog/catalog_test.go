package catalog

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func source(version string, builds ...string) Source {
	return Source{
		ID: "acme.dimmer", Name: "Dimmer", Target: Client, TestedBuilds: builds,
		Release: Release{Version: version, Tag: "v" + version, Asset: AssetName},
	}
}

func update(t *testing.T, data []byte, sources ...Source) []byte {
	t.Helper()
	result, _, err := Update(data, sources)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func versions(t *testing.T, data []byte) (string, []string) {
	t.Helper()
	c, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	var older []string
	for _, r := range c.Mods[0].Previous {
		older = append(older, r.Version)
	}
	return c.Mods[0].Release.Version, older
}

func TestFirstRun(t *testing.T) {
	first := update(t, nil, source("1.0.0", "0.7.21-B1194"))
	want := `{
  "catalog": 1,
  "name": "TODO_FILL_NAME",
  "mods": [
    {
      "id": "acme.dimmer",
      "target": "client",
      "name": "Dimmer",
      "summary": "TODO_FILL_SUMMARY",
      "release": {
        "version": "1.0.0",
        "tag": "v1.0.0",
        "asset": "mtmod-federation.zip"
      },
      "testedBuilds": [
        "0.7.21-B1194"
      ]
    }
  ]
}
`
	if string(first) != want {
		t.Fatalf("got:\n%s", first)
	}
	if _, err := Check(t.TempDir(), "acme", first); err == nil || !strings.Contains(err.Error(), "placeholders") {
		t.Fatalf("accepted placeholders: %v", err)
	}
	server := source("1.0.0")
	server.Target = Dedicated
	if result, notes, err := Update(nil, []Source{server}); result != nil || err != nil || len(notes) != 1 {
		t.Fatalf("created a catalog for a server mod: %s %v %v", result, notes, err)
	}
}

// The author's texts, unknown fields, key order and even escapes survive.
func TestUpdateKeepsWhatTheAuthorWrote(t *testing.T) {
	written := `{
  "name": "Night \u0053hift <Mods>",
  "catalog": 1,
  "later": {
    "x": 1.50
  },
  "mods": [
    {
      "summary": "Dims & dims.",
      "id": "acme.dimmer",
      "target": "client",
      "release": {
        "version": "1.0.0",
        "tag": "v1.0.0",
        "asset": "mtmod-federation.zip"
      },
      "name": "My own name",
      "mine": [
        true,
        null
      ]
    }
  ]
}
`
	if result, notes, err := Update([]byte(written), []Source{source("1.0.0")}); result != nil || notes != nil || err != nil {
		t.Fatalf("rewrote a current catalog: %s %v %v", result, notes, err)
	}
	got := update(t, []byte(written), source("1.1.0"))
	want := strings.Replace(written, `      "release": {
        "version": "1.0.0",
        "tag": "v1.0.0",
        "asset": "mtmod-federation.zip"
      },
`, `      "release": {
        "version": "1.1.0",
        "tag": "v1.1.0",
        "asset": "mtmod-federation.zip"
      },
      "previous": [
        {
          "version": "1.0.0",
          "tag": "v1.0.0",
          "asset": "mtmod-federation.zip"
        }
      ],
`, 1)
	if string(got) != want {
		t.Fatalf("got:\n%s", got)
	}
	// A compact file gets the standard layout once and stays there.
	compact := update(t, []byte(`{"catalog":1,"name":"N","mods":[]}`), source("1.0.0"))
	if !bytes.HasPrefix(compact, []byte("{\n  \"catalog\": 1,\n")) || !bytes.HasSuffix(compact, []byte("}\n")) {
		t.Fatalf("layout:\n%s", compact)
	}
}

func TestPreviousReleases(t *testing.T) {
	data := update(t, nil, source("1.0.0"))
	for i := 1; i <= 12; i++ {
		data = update(t, data, source(fmt.Sprintf("1.%d.0", i)))
	}
	current, older := versions(t, data)
	want := []string{"1.11.0", "1.10.0", "1.9.0", "1.8.0", "1.7.0", "1.6.0", "1.5.0", "1.4.0", "1.3.0", "1.2.0"}
	if current != "1.12.0" || !slices.Equal(older, want) {
		t.Fatalf("%s %v", current, older)
	}
	// Going back to an older version leaves neither it nor newer ones behind.
	current, older = versions(t, update(t, data, source("1.10.0")))
	if current != "1.10.0" || older[0] != "1.9.0" || slices.Contains(older, "1.10.0") || slices.Contains(older, "1.12.0") {
		t.Fatalf("%s %v", current, older)
	}
	// A new tag for the same version is not an older release.
	moved := source("1.12.0")
	moved.Release.Tag = "v9.0.0"
	if current, older = versions(t, update(t, data, moved)); current != "1.12.0" || !slices.Equal(older, want) {
		t.Fatalf("%s %v", current, older)
	}
}

func TestTestedBuilds(t *testing.T) {
	data := update(t, nil, source("1.0.0", "0.7.20-B1171"))
	for _, builds := range [][]string{{"0.7.20-B1171", "0.7.21-B1194"}, nil} {
		data = update(t, data, source("1.0.0", builds...))
		c, err := Parse(data)
		if err != nil || !slices.Equal(c.Mods[0].TestedBuilds, builds) || len(c.Mods[0].Previous) != 0 {
			t.Fatalf("%v: %v\n%s", builds, err, data)
		}
	}
}

func TestSeveralModsShareARelease(t *testing.T) {
	other := source("1.0.0")
	other.ID, other.Name = "acme.cargo", "Cargo"
	c, err := Parse(update(t, nil, source("1.0.0"), other))
	if err != nil || len(c.Mods) != 2 || c.Mods[0].Release != c.Mods[1].Release || c.Mods[1].ID != "acme.cargo" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestOutdated(t *testing.T) {
	c, err := Parse(update(t, nil, source("1.0.0", "0.7.21-B1194")))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Outdated([]Source{source("1.0.0", "0.7.21-B1194")}); got != nil {
		t.Fatal(got)
	}
	got := strings.Join(c.Outdated([]Source{source("1.1.0")}), "\n")
	for _, want := range []string{"release.version is 1.0.0", "release.tag is v1.0.0", "testedBuilds"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	missing := source("1.0.0")
	missing.ID = "acme.cargo"
	if got := c.Outdated([]Source{missing}); len(got) != 1 {
		t.Fatal(got)
	}
	missing.Target = Dedicated
	if got := c.Outdated([]Source{missing}); got != nil {
		t.Fatal(got)
	}
}

func TestSpecExample(t *testing.T) {
	data, err := os.ReadFile("testdata/spec-example.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(data)
	if err != nil || len(c.Mods) != 2 || c.Mods[0].Translations["pl"].Captions[1] != "Suwak jasności" {
		t.Fatalf("%+v %v", c, err)
	}
}

const valid = `{"catalog":1,"name":"N","mods":[{"id":"acme.a","target":"client","name":"A","summary":"S",` +
	`"release":{"version":"1.0.0","tag":"v1.0.0","asset":"mtmod-federation.zip"}EXTRA}]}`

func TestSchemaRules(t *testing.T) {
	mod := func(extra string) string { return strings.Replace(valid, "EXTRA", extra, 1) }
	change := func(old, new string) string { return strings.Replace(mod(""), old, new, 1) }
	long := func(n int) string { return strings.Repeat("ż", n) }
	many := func(item string, n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
	}
	release := `{"version":"0.1.0","tag":"v0.1.0","asset":"a.zip"}`

	accepted := []string{
		mod(""), mod(`,"unknown":{"a":1}`),
		mod(`,"description":"` + long(8000) + `"`),
		change(`"summary":"S"`, `"summary":"`+long(140)+`"`),
		mod(`,"icon":"a/b c/icon.PNG","changelog":".github/CHANGELOG.md"`),
		mod(`,"screenshots":[{"file":"a.jpg"},{"file":"b.jpeg"},{"file":"c.png"}]`),
		mod(`,"homepage":"https://github.com/acme/mods/tree/main/a#top"`),
		mod(`,"changes":` + many(`"x"`, 10) + `,"tags":` + many(`"x"`, 5) + `,"previous":` + many(release, 10)),
	}
	for _, data := range accepted {
		if _, err := Parse([]byte(data)); err != nil {
			t.Errorf("rejected %.200s: %v", data, err)
		}
	}

	rejected := map[string]string{
		"format":            change(`"catalog":1`, `"catalog":2`),
		"no name":           change(`"name":"N",`, ``),
		"long name":         change(`"name":"A"`, `"name":"`+long(61)+`"`),
		"long summary":      change(`"summary":"S"`, `"summary":"`+long(141)+`"`),
		"two lines":         change(`"summary":"S"`, `"summary":"a\nb"`),
		"no summary":        change(`"summary":"S",`, ``),
		"target":            change(`"target":"client"`, `"target":"both"`),
		"id":                change(`"id":"acme.a"`, `"id":"Acme A"`),
		"no release":        change(`"release"`, `"Release"`),
		"release candidate": change(`"version":"1.0.0"`, `"version":"1.0.0-rc.1"`),
		"tag path":          change(`"tag":"v1.0.0"`, `"tag":"../v1"`),
		"asset path":        change(`"asset":"mtmod-federation.zip"`, `"asset":"a/b.zip"`),
		"duplicate key":     mod(`,"summary":"other"`),
		"long description":  mod(`,"description":"` + long(8001) + `"`),
		"changes":           mod(`,"changes":` + many(`"x"`, 11)),
		"long change":       mod(`,"changes":["` + long(121) + `"]`),
		"tags":              mod(`,"tags":` + many(`"x"`, 6)),
		"two words":         mod(`,"tags":["a b"]`),
		"screenshots":       mod(`,"screenshots":` + many(`{"file":"a.png"}`, 9)),
		"caption":           mod(`,"screenshots":[{"file":"a.png","caption":"` + long(121) + `"}]`),
		"previous":          mod(`,"previous":` + many(release, 11)),
		"build":             mod(`,"testedBuilds":["0.7.21"]`),
		"translation":       mod(`,"translations":{"pl":{"summary":"` + long(141) + `"}}`),
		"icon type":         mod(`,"icon":"a.jpg"`),
		"screenshot type":   mod(`,"screenshots":[{"file":"a.gif"}]`),
		"http":              mod(`,"homepage":"http://github.com/acme/mods"`),
		"other host":        mod(`,"homepage":"https://example.com/acme"`),
		"look-alike host":   mod(`,"homepage":"https://github.com.evil.test/acme/x"`),
		"escaping link":     mod(`,"homepage":"https://github.com/acme/../evil/x"`),
		"encoded link":      mod(`,"homepage":"https://github.com/acme/%2e%2e/evil"`),
		"many mods": `{"catalog":1,"name":"N","mods":` +
			many(strings.TrimSuffix(strings.SplitN(mod(""), `"mods":[`, 2)[1], "]}"), 51) + `}`,
		"too big":  mod(`,"x":"` + strings.Repeat("a", MaxSize) + `"`),
		"BOM":      "\ufeff" + mod(""),
		"not UTF8": change(`"S"`, "\"\xff\""),
		"trailing": mod("") + "{}",
	}
	for _, name := range []string{"/a.png", "../a.png", "a/../b.png", "a..b.png", `a\\b.png`, "c:a.png", "a?.png", "a#.png", "a%20.png", "a//b.png", "./a.png", "a/./b.png", ""} {
		rejected["path "+name] = mod(`,"icon":"` + name + `"`)
		rejected["changelog "+name+"/"] = mod(`,"changelog":"` + name + `/"`)
	}
	for name, data := range rejected {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("%s: accepted %.300s", name, data)
		}
	}
}

func pngImage(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func jpegImage(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// padded makes a valid PNG larger with an ancillary chunk.
func padded(data []byte, size int) []byte {
	body := append([]byte("tEXt"), make([]byte, size)...)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(size))
	chunk = binary.BigEndian.AppendUint32(append(chunk, body...), crc32.ChecksumIEEE(body))
	end := len(data) - 12
	return slices.Concat(data[:end], chunk, data[end:])
}

func TestCheckFiles(t *testing.T) {
	check := func(t *testing.T, extra, name string, content []byte) error {
		t.Helper()
		root := t.TempDir()
		if content != nil {
			full := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, content, 0644); err != nil {
				t.Fatal(err)
			}
		}
		_, err := Check(root, "acme", []byte(strings.Replace(valid, "EXTRA", extra, 1)))
		return err
	}
	icon := `,"icon":"art/icon.png"`
	shot := func(name string) string { return `,"screenshots":[{"file":"art/` + name + `"}]` }
	log := `,"changelog":"CHANGELOG.md"`
	for name, test := range map[string]struct {
		extra, file string
		content     []byte
		want        string // empty: accepted
	}{
		"icon 128":          {icon, "art/icon.png", pngImage(t, 128, 128), ""},
		"icon 512":          {icon, "art/icon.png", pngImage(t, 512, 512), ""},
		"icon small":        {icon, "art/icon.png", pngImage(t, 127, 127), "square PNG"},
		"icon large":        {icon, "art/icon.png", pngImage(t, 513, 513), "square PNG"},
		"icon not square":   {icon, "art/icon.png", pngImage(t, 200, 201), "square PNG"},
		"icon is a JPEG":    {icon, "art/icon.png", jpegImage(t, 128, 128), "square PNG"},
		"icon bytes":        {icon, "art/icon.png", padded(pngImage(t, 128, 128), MaxIcon), "at most 262144"},
		"icon missing":      {icon, "", nil, "not found"},
		"icon case":         {icon, "art/Icon.png", pngImage(t, 128, 128), "letter case"},
		"icon is a folder":  {icon, "art/icon.png/x", []byte("x"), "not a regular file"},
		"icon text":         {icon, "art/icon.png", []byte("<svg/>"), "not a PNG or JPEG"},
		"shot PNG":          {shot("a.png"), "art/a.png", pngImage(t, 1280, 720), ""},
		"shot JPEG":         {shot("a.jpg"), "art/a.jpg", jpegImage(t, 3840, 2160), ""},
		"shot small":        {shot("a.png"), "art/a.png", pngImage(t, 1279, 720), "this is 1279x720"},
		"shot wide":         {shot("a.png"), "art/a.png", pngImage(t, 3841, 720), "this is 3841x720"},
		"shot tall":         {shot("a.png"), "art/a.png", pngImage(t, 1280, 2161), "this is 1280x2161"},
		"shot wrong name":   {shot("a.jpg"), "art/a.jpg", pngImage(t, 1280, 720), "the name says jpeg"},
		"shot bytes":        {shot("a.png"), "art/a.png", padded(pngImage(t, 1280, 720), MaxScreenshot), "at most 2097152"},
		"shot missing":      {shot("a.png"), "", nil, "not found"},
		"changelog":         {log, "CHANGELOG.md", bytes.Repeat([]byte("a"), MaxChangelog), ""},
		"changelog big":     {log, "CHANGELOG.md", bytes.Repeat([]byte("a"), MaxChangelog+1), "at most 65536"},
		"changelog binary":  {log, "CHANGELOG.md", []byte{0xff, 0xfe}, "UTF-8"},
		"changelog missing": {log, "", nil, "not found"},
		"own page":          {`,"homepage":"https://github.com/ACME/mods"`, "", nil, ""},
		"foreign page":      {`,"homepage":"https://github.com/evil/mods"`, "", nil, "page of the repository owner"},
		"prefix of owner":   {`,"homepage":"https://github.com/acme-evil/mods"`, "", nil, "page of the repository owner"},
		"previous newer":    {`,"previous":[{"version":"1.0.1","tag":"v1.0.1","asset":"a.zip"}]`, "", nil, "older releases"},
		"previous order": {`,"previous":[{"version":"0.1.0","tag":"v0.1.0","asset":"a.zip"},{"version":"0.2.0","tag":"v0.2.0","asset":"a.zip"}]`,
			"", nil, "older releases"},
	} {
		t.Run(name, func(t *testing.T) {
			err := check(t, test.extra, test.file, test.content)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("got %v, want %q", err, test.want)
			}
		})
	}
	twice := strings.Replace(valid, "EXTRA", `},{"id":"acme.a","target":"client","name":"A","summary":"S","release":{"version":"1.0.0","tag":"v1.0.0","asset":"a.zip"}`, 1)
	if _, err := Check(t.TempDir(), "acme", []byte(twice)); err == nil || !strings.Contains(err.Error(), "listed twice") {
		t.Fatal(err)
	}
	page := strings.Replace(valid, "EXTRA", `,"homepage":"https://github.com/acme/mods"`, 1)
	if _, err := Check(t.TempDir(), "", []byte(page)); err == nil || !strings.Contains(err.Error(), "--owner") {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "real.md"), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("real.md", filepath.Join(root, "CHANGELOG.md")); err != nil {
			t.Fatal(err)
		}
		if _, err := Check(root, "acme", []byte(strings.Replace(valid, "EXTRA", log, 1))); err == nil || !strings.Contains(err.Error(), "symbolic") {
			t.Fatal(err)
		}
	}
}
