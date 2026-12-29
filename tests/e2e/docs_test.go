package e2e

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// tomlExamples returns the TOML blocks of a page. A block shows one or more
// tables; the keys a complete file needs besides them come from base.
func tomlExamples(t *testing.T, page string, base []byte) [][]byte {
	t.Helper()
	text := string(read(t, filepath.Join("../../docs", page)))
	var examples [][]byte
	for _, block := range regexp.MustCompile("(?ms)^```toml\n(.*?)^```$").FindAllStringSubmatch(text, -1) {
		var full, shown map[string]any
		must(t, toml.Unmarshal(base, &full))
		if err := toml.Unmarshal([]byte(block[1]), &shown); err != nil {
			t.Fatalf("%s: %v\n%s", page, err, block[1])
		}
		for name, value := range shown {
			table, isTable := value.(map[string]any)
			if existing, ok := full[name].(map[string]any); ok && isTable {
				maps.Copy(existing, table)
			} else {
				full[name] = value
			}
		}
		data, err := toml.Marshal(full)
		must(t, err)
		examples = append(examples, data)
	}
	if len(examples) == 0 {
		t.Fatalf("%s has no TOML examples", page)
	}
	return examples
}

func TestDocumentedRecipes(t *testing.T) {
	t.Setenv("MOTORTOWN_VT_API_KEY", "")
	root, err := filepath.Abs("../..")
	must(t, err)
	mtmod := filepath.Join(t.TempDir(), "mtmod.exe")
	run(t, root, "go", "build", "-o", mtmod, "./cmd/mtmod")
	base := []byte(`
[mod]
id = "you.hello-mod"
name = "Hello Mod"
version = "0.1.0"
target = "dedicated"
repository = "you/hello-mod"
[compatibility]
mod_loader = "1.x"
[entrypoints]
lua = "Scripts/main.lua"
`)
	for _, recipe := range tomlExamples(t, "recipe.md", base) {
		dir := t.TempDir()
		must(t, os.CopyFS(filepath.Join(dir, "mod"), os.DirFS(filepath.Join(root, "examples/hello-mod/mod"))))
		must(t, os.MkdirAll(filepath.Join(dir, "mod/native"), 0o755))
		write(t, filepath.Join(dir, "mod/native/sample.dll"), []byte("harmless fixture bytes"))
		write(t, filepath.Join(dir, "creator-release.toml"), recipe)
		run(t, dir, mtmod, "bundle", "./mod", "--unsigned", "--vt", "off", "--commit", strings.Repeat("a", 40), "--output", "dist")
	}
}

func TestDocumentedSettings(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "motortown.toml")
	must(t, commands.Init(profile))
	base := append(read(t, profile), []byte("\n[source]\ntype = 'github-release'\nrepository = 'you/hello-mod'\n")...)
	for _, settings := range tomlExamples(t, "mtpm.md", base) {
		// Tables such as [dependencies."you.hello-mod".security] extend an entry
		// that has a version.
		var project map[string]any
		must(t, toml.Unmarshal(settings, &project))
		if dependencies, ok := project["dependencies"].(map[string]any); ok {
			for _, dependency := range dependencies {
				if entry := dependency.(map[string]any); entry["version"] == nil {
					entry["version"] = "0.1.0"
				}
			}
		}
		data, err := toml.Marshal(project)
		must(t, err)
		text := strings.ReplaceAll(string(data), "<fingerprint>", strings.Repeat("a", 64))
		if _, err := manifest.ParseProject([]byte(text)); err != nil {
			t.Errorf("%v\n%s", err, text)
		}
	}
}
