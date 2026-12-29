package manifest

import (
	"reflect"
	"strings"
	"testing"
)

const handWritten = `# Settings for our server. Kept in git.
schema = "motortown/v1"

[project]
name = "motortown" # written to the lock

[target]
game = "MotorTown"
root = "."

[runtime]
hot_reload = false   # never on production

# The speed mod the players asked for.
[dependencies."you.speed"]
version = "0.1.0"
source = "github:you/speed"
package_path = "dedicated"

[dependencies."you.speed".config]
# seconds between checks
interval_seconds = 30

# Passwords come from the environment.
[secrets]
"payload/config.json#/password" = "env:PASSWORD"
`

var (
	sha   = strings.Repeat("a", 64)
	other = strings.Repeat("b", 64)
)

// replaced changes one part of a file that must hold it exactly once.
func replaced(t *testing.T, text, old, new string) string {
	t.Helper()
	if strings.Count(text, old) != 1 {
		t.Fatalf("%q is not once in the file", old)
	}
	return strings.Replace(text, old, new, 1)
}

func dependency(p *Project, id string, change func(*Dependency)) {
	dep := p.Dependencies[id]
	change(&dep)
	p.Dependencies[id] = dep
}

func allowUnscanned(id, sha string) func(*Project) {
	return func(p *Project) {
		dependency(p, id, func(d *Dependency) { d.Security.AllowUnscanned = append(d.Security.AllowUnscanned, sha) })
	}
}

func addDependency(p *Project) {
	p.Dependencies["you.new"] = Dependency{
		Version: "1.0.0", Source: "github:you/new", PackagePath: "server",
		Features: map[string]bool{"count_starts": true},
		Config:   map[string]any{"limit": int64(5), "ratio": 1.5, "names": []any{"a"}, "nested": map[string]any{"on": true}},
	}
}

func TestEditProjectChangesOnlyAffectedLines(t *testing.T) {
	config := "interval_seconds = 30\n"
	security := "\n[dependencies.\"you.speed\".security]\nallow_unscanned = [\"" + sha + "\"]\n"
	added := `
[dependencies."you.new"]
version = "1.0.0"
source = "github:you/new"
package_path = "server"

[dependencies."you.new".features]
count_starts = true

[dependencies."you.new".config]
limit = 5
names = ["a"]
ratio = 1.5

[dependencies."you.new".config.nested]
on = true
`
	withSecurity := replaced(t, handWritten, config, config+security)
	inline := handWritten[:strings.Index(handWritten, "# The speed")] +
		"[dependencies]\n# The speed mod.\n'you.speed' = { version = '0.1.0', source = 'github:you/speed' }\n'you.other' = { version = '2.0.0', source = 'github:you/other' } # keep\n"
	inlineOne := inline[:strings.Index(inline, "'you.other'")]
	inlineOne = replaced(t, inlineOne, "# The speed mod.\n", "")
	dotted := handWritten[:strings.Index(handWritten, "# The speed")] +
		"[dependencies.\"you.speed\"]\nversion = \"0.1.0\"\nsource = \"github:you/speed\"\nsecurity.allow_unscanned = [\"" + sha + "\"]\n"
	arrays := replaced(t, handWritten, config, config+"\n[dependencies.\"you.speed\".security]\nacknowledge_findings = [\n  \"one\", # reviewed in May\n]\n")

	for _, test := range []struct {
		name, file, want string
		change           func(*Project)
	}{
		{name: "nothing to record", file: handWritten, want: handWritten, change: func(*Project) {}},
		{name: "accept an unscanned package", file: handWritten, want: withSecurity, change: allowUnscanned("you.speed", sha)},
		{name: "accept another package in the same table", file: withSecurity,
			want: replaced(t, withSecurity, sha+"\"]", sha+"\", \""+other+"\"]"), change: allowUnscanned("you.speed", other)},
		{name: "acknowledge a finding next to an accepted package", file: withSecurity,
			want: replaced(t, withSecurity, sha+"\"]\n", sha+"\"]\nacknowledge_findings = [\"finding\"]\n"),
			change: func(p *Project) {
				dependency(p, "you.speed", func(d *Dependency) { d.Security.AcknowledgeFindings = []string{"finding"} })
			}},
		{name: "append to a list with a comment", file: arrays,
			want: replaced(t, arrays, "# reviewed in May\n", "# reviewed in May\n  \"two\",\n"),
			change: func(p *Project) {
				dependency(p, "you.speed", func(d *Dependency) { d.Security.AcknowledgeFindings = []string{"one", "two"} })
			}},
		{name: "accept for every package", file: handWritten,
			want:   handWritten + "\n[security]\nallow_unscanned = [\"" + sha + "\"]\n",
			change: func(p *Project) { p.Security.AllowUnscanned = []string{sha} }},
		{name: "add a dependency", file: handWritten, want: replaced(t, handWritten, config, config+added), change: addDependency},
		{name: "remove the added dependency", file: replaced(t, handWritten, config, config+added), want: handWritten,
			change: func(p *Project) { delete(p.Dependencies, "you.new") }},
		{name: "remove a dependency with its tables and comments", file: withSecurity,
			want:   handWritten[:strings.Index(handWritten, "# The speed")] + handWritten[strings.Index(handWritten, "# Passwords"):],
			change: func(p *Project) { delete(p.Dependencies, "you.speed") }},
		{name: "change a version", file: handWritten, want: replaced(t, handWritten, `"0.1.0"`, `"0.2.0"`),
			change: func(p *Project) { dependency(p, "you.speed", func(d *Dependency) { d.Version = "0.2.0" }) }},
		{name: "update drops the pinned commit and asset",
			file: replaced(t, handWritten, "version = \"0.1.0\"\n", "# pinned for the event\ncommit = \""+strings.Repeat("c", 40)+"\"\nversion = \"0.1.0\" # for now\nasset = \"speed.zip\"\n"),
			want: replaced(t, handWritten, "version = \"0.1.0\"\n", "# pinned for the event\nversion = \"0.2.0\" # for now\n"),
			change: func(p *Project) {
				dependency(p, "you.speed", func(d *Dependency) { d.Version, d.Commit, d.Asset = "0.2.0", "", "" })
			}},
		{name: "set a feature", file: handWritten,
			want: replaced(t, handWritten, config, config+"\n[dependencies.\"you.speed\".features]\ncount_starts = true\n"),
			change: func(p *Project) {
				dependency(p, "you.speed", func(d *Dependency) { d.Features = map[string]bool{"count_starts": true} })
			}},
		{name: "change a setting", file: handWritten, want: replaced(t, handWritten, config, "interval_seconds = 60\n"),
			change: func(p *Project) {
				dependency(p, "you.speed", func(d *Dependency) { d.Config = map[string]any{"interval_seconds": int64(60)} })
			}},
		{name: "fill an empty table", file: replaced(t, handWritten, config, config+"\n[dependencies.\"you.speed\".security]\n# none yet\n"),
			want:   replaced(t, handWritten, config, config+"\n[dependencies.\"you.speed\".security]\nallow_unscanned = [\""+sha+"\"]\n# none yet\n"),
			change: allowUnscanned("you.speed", sha)},
		{name: "inline dependency, single quotes", file: inline,
			want:   replaced(t, inline, "'github:you/speed' }", "'github:you/speed', security = { allow_unscanned = ['"+sha+"'] } }"),
			change: allowUnscanned("you.speed", sha)},
		{name: "add beside inline dependencies", file: inline,
			want:   inline + "'you.new' = { version = '1.0.0', source = 'github:you/new' }\n",
			change: func(p *Project) { p.Dependencies["you.new"] = Dependency{Version: "1.0.0", Source: "github:you/new"} }},
		{name: "remove an inline dependency", file: inline,
			want:   replaced(t, inline, "# The speed mod.\n'you.speed' = { version = '0.1.0', source = 'github:you/speed' }\n", ""),
			change: func(p *Project) { delete(p.Dependencies, "you.speed") }},
		{name: "remove the last dependency under its own table", file: inlineOne,
			want:   replaced(t, inlineOne, "'you.speed' = { version = '0.1.0', source = 'github:you/speed' }\n", ""),
			change: func(p *Project) { delete(p.Dependencies, "you.speed") }},
		{name: "dotted keys", file: dotted, want: dotted + "security.acknowledge_findings = [\"finding\"]\n",
			change: func(p *Project) {
				dependency(p, "you.speed", func(d *Dependency) { d.Security.AcknowledgeFindings = []string{"finding"} })
			}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Each case also runs as written on Windows and without a final newline.
			for _, variant := range []struct {
				name string
				of   func(string) string
			}{
				{"LF", func(s string) string { return s }},
				{"CRLF", func(s string) string {
					return strings.ReplaceAll(s, "\n", "\r\n")
				}},
				{"no final newline", func(s string) string { return strings.TrimSuffix(s, "\n") }},
			} {
				file, want := variant.of(test.file), variant.of(test.want)
				desired, err := ParseProject([]byte(file))
				if err != nil {
					t.Fatal(err)
				}
				test.change(&desired)
				got, err := EditProject([]byte(file), desired)
				if err != nil {
					t.Fatalf("%s: %v", variant.name, err)
				}
				if string(got) != want {
					t.Fatalf("%s:\n%q\nwant\n%q", variant.name, got, want)
				}
				_, intended, err := projectTree(desired)
				if err != nil {
					t.Fatal(err)
				}
				parsed, err := ParseProject(got)
				if err != nil {
					t.Fatal(err)
				}
				if _, declared, err := projectTree(parsed); err != nil || !reflect.DeepEqual(declared, intended) {
					t.Fatalf("%s declares %v, want %v: %v", variant.name, declared, intended, err)
				}
			}
		})
	}
}

func TestEditProjectRefusesToLoseComments(t *testing.T) {
	file := []byte(replaced(t, handWritten, "interval_seconds = 30\n", "names = [\n  \"a\", # the first\n]\n"))
	desired, err := ParseProject(file)
	if err != nil {
		t.Fatal(err)
	}
	dependency(&desired, "you.speed", func(d *Dependency) { d.Config = map[string]any{"names": []any{"b"}} })
	if got, err := EditProject(file, desired); got != nil || err == nil || !strings.Contains(err.Error(), "would lose its comments") {
		t.Fatalf("%q, %v", got, err)
	}
}

func TestEditProjectTargetType(t *testing.T) {
	edit := func(text, target string) string {
		t.Helper()
		project, err := ParseProject([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		project.Target.Type = target
		// Measured from the installed game, never written.
		project.Target.ClientEXESHA256 = sha
		got, err := EditProject([]byte(text), project)
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	if got := edit(handWritten, ""); got != handWritten {
		t.Fatalf("unchanged target rewrote the file:\n%s", got)
	}
	if got, want := edit(handWritten, Client), replaced(t, handWritten, "root = \".\"\n", "root = \".\"\ntype = \"client\"\n"); got != want {
		t.Fatalf("adding a type:\n%s", got)
	}
	server := replaced(t, handWritten, "[target]\n", "[target]\ntype = \"dedicated\" # our server\n")
	if got, want := edit(server, Client), replaced(t, server, `"dedicated" # our server`, `"client" # our server`); got != want {
		t.Fatalf("changing a type:\n%s", got)
	}
}
