package commands

import (
	"os"
	"strings"
	"testing"
	"time"
)

const operatorProfile = `# Our server. Kept in git.
schema = "motortown/v1"

[project]
name = "motortown"

[target]
game = "MotorTown"
root = "."

[runtime]
hot_reload = false # never on production
`

const operatorDependency = `
# The demo mod.
[dependencies."publisher.demo"]
version = "1.0.0"
source = "github:publisher/repository"
package_path = "runtime"
`

func TestCommandsKeepTheOperatorsText(t *testing.T) {
	// A profile with CRLF line ends or without a final newline stays that way.
	for _, test := range []struct {
		name string
		of   func(string) string
	}{
		{"LF", func(s string) string { return s }},
		{"CRLF", func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }},
		{"no final newline", func(s string) string { return strings.TrimSuffix(s, "\n") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, registry, project := newFixture(t)
			sha := registry.scanFixture(t, 0, 0)
			write := func(text string) {
				t.Helper()
				if err := os.WriteFile(project, []byte(test.of(text)), 0600); err != nil {
					t.Fatal(err)
				}
			}
			expect := func(step string, err error, text string) {
				t.Helper()
				if err != nil {
					t.Fatalf("%s: %v", step, err)
				}
				if got := string(mustRead(t, project)); got != test.of(text) {
					t.Fatalf("%s:\n%q\nwant\n%q", step, got, test.of(text))
				}
			}
			unchanged := func(step string, run func() error) {
				t.Helper()
				before := string(mustRead(t, project))
				past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
				if err := os.Chtimes(project, past, past); err != nil {
					t.Fatal(err)
				}
				if err := run(); err != nil {
					t.Fatalf("%s: %v", step, err)
				}
				info, err := os.Stat(project)
				if err != nil || !info.ModTime().Equal(past) || string(mustRead(t, project)) != before {
					t.Fatalf("%s wrote the profile: %v", step, err)
				}
			}
			accepted := "\n[dependencies.\"publisher.demo\".security]\nallow_unscanned = [\"" + sha + "\"]\n"

			write(operatorProfile + operatorDependency)
			err := svc.Install(t.Context(), project, false)
			expect("install --allow no-scan", err, operatorProfile+operatorDependency+accepted)

			svc.Allow = nil
			unchanged("install", func() error { return svc.Install(t.Context(), project, false) })
			unchanged("install --locked", func() error { return svc.Install(t.Context(), project, true) })

			svc.Allow = allowValues(svc.UpdateTo(t.Context(), project, fixtureID, "1.1.0"))
			err = svc.UpdateTo(t.Context(), project, fixtureID, "1.1.0")
			if err != nil {
				t.Fatal(err)
			}
			updated := string(mustRead(t, project))
			// 1.1.0 is flagged: update changes the version and records the finding.
			start := strings.Index(updated, "acknowledge_findings")
			if start < 0 {
				t.Fatalf("finding not recorded: %q", updated)
			}
			finding := updated[start : start+strings.IndexByte(updated[start:], ']')+1]
			expect("update", nil, operatorProfile+strings.Replace(operatorDependency, "1.0.0", "1.1.0", 1)+accepted+finding+"\n")

			expect("remove", svc.Remove(t.Context(), project, fixtureID), operatorProfile)

			svc.Allow = []string{NoScan}
			err = svc.Add(t.Context(), project, demo("1.0.0"), Overrides{Features: map[string]bool{"startup": true}})
			expect("add --feature --allow", err, operatorProfile+`
[dependencies."publisher.demo"]
version = "1.0.0"
source = "github:publisher/repository"
package_path = "runtime"

[dependencies."publisher.demo".features]
startup = true
`+accepted)
			unchanged("uninstall", func() error { return svc.Uninstall(t.Context(), project) })
			unchanged("prune", func() error { return svc.Prune(t.Context(), project, false) })
		})
	}
}
