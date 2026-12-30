package catalog

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestReadHidesOnlyTheBrokenMod(t *testing.T) {
	entry := func(id, extra string) string {
		return `{"id":"` + id + `","target":"client","name":"A","summary":"S","release":{"version":"1.0.0","tag":"v1.0.0","asset":"mtmod-federation.zip"}` + extra + `}`
	}
	data := `{"catalog":1,"name":"N","homepage":"https://github.com/evil/x","mods":[` + strings.Join([]string{
		entry("acme.good", `,"homepage":"https://github.com/ACME/x"`),
		entry("acme.page", `,"homepage":"https://github.com/evil/x"`),
		entry("acme.path", `,"homepage":"https://github.com/acme/../evil"`),
		entry("acme.type", `,"homepage":7`),
		entry("acme.good", ""),
		entry("acme.icon", `,"icon":"../a.png"`),
		entry("acme.old", `,"previous":[{"version":"1.0.0","tag":"v1","asset":"mtmod-federation.zip"}]`),
		strings.Replace(entry("acme.asset", ""), "mtmod-federation.zip", "other.zip", 1),
		entry("acme.todo", `,"description":"TODO_FILL_X"`),
		`7`,
	}, ",") + `]}`
	c, hidden, err := Read("acme", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Mods) != 4 || c.Mods[0].Homepage == "" || c.Homepage != "" {
		t.Fatalf("%+v", c)
	}
	for _, mod := range c.Mods[1:] {
		if mod.Homepage != "" {
			t.Errorf("%s keeps a foreign page", mod.ID)
		}
	}
	want := []string{"acme.good", "acme.icon", "acme.old", "acme.asset", "acme.todo", ""}
	if len(hidden) != len(want) {
		t.Fatalf("%+v", hidden)
	}
	for i, id := range want {
		if hidden[i].ID != id || hidden[i].Index != i+4 || hidden[i].Reason == nil {
			t.Errorf("%+v, want %q", hidden[i], id)
		}
	}
}

func TestReadWholeCatalog(t *testing.T) {
	example, err := os.ReadFile("testdata/spec-example.json")
	if err != nil {
		t.Fatal(err)
	}
	if c, hidden, err := Read("example-garage", example); err != nil || len(hidden) != 0 || len(c.Mods) != 2 || c.Homepage == "" {
		t.Fatalf("%v %v", hidden, err)
	}
	if _, _, err := Read("a", []byte(`{"catalog":2,"anything":[]}`)); !errors.Is(err, ErrTooNew) {
		t.Fatal(err)
	}
	for _, data := range []string{
		``, `[]`, `{"catalog":0,"name":"N","mods":[]}`, `{"name":"N","mods":[]}`, `{"catalog":1,"mods":[]}`,
		`{"catalog":1,"name":"N"}`, `{"catalog":1,"name":"N","mods":{}}`, `{"catalog":1,"name":"N","mods":[]}x`,
		`{"catalog":1,"name":"N","name":"M","mods":[]}`, `{"catalog":1,"name":"N","mods":[` + strings.TrimSuffix(strings.Repeat("7,", 51), ",") + `]}`,
	} {
		if _, _, err := Read("a", []byte(data)); err == nil || errors.Is(err, ErrTooNew) {
			t.Errorf("%s: %v", data, err)
		}
	}
}
