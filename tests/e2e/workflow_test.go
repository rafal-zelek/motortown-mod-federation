package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// workflowStep returns the script of one step of the release workflow.
func workflowStep(t *testing.T, name string) string {
	t.Helper()
	text := strings.ReplaceAll(string(read(t, "../../.github/workflows/mod-release.yml")), "\r\n", "\n")
	_, step, found := strings.Cut(text, "      - name: "+name+"\n")
	step, _, _ = strings.Cut(step, "\n      - ")
	_, script, hasScript := strings.Cut(step, "        run: |\n")
	if !found || !hasScript {
		t.Fatalf("no step %q with a script", name)
	}
	var lines []string
	for _, line := range strings.Split(script, "\n") {
		if line != "" && !strings.HasPrefix(line, "          ") {
			break
		}
		lines = append(lines, strings.TrimPrefix(line, "          "))
	}
	return strings.Join(lines, "\n")
}

func TestWorkflowChecksTheCatalog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the workflow runs its scripts on Linux")
	}
	script := workflowStep(t, "Check the mod catalog")
	root, err := filepath.Abs("../..")
	must(t, err)
	temp := t.TempDir()
	run(t, root, "go", "build", "-o", filepath.Join(temp, "mtmod"), "./cmd/mtmod")
	work := t.TempDir()
	source := filepath.Join(work, "source")
	must(t, os.CopyFS(source, os.DirFS(filepath.Join(root, "cmd/mtmod/testdata/catalog-repo"))))
	step := func(tag, version string) (string, error) {
		command := exec.Command("bash", "-c", script)
		command.Dir = work
		command.Env = append(os.Environ(), "RUNNER_TEMP="+temp, "RECIPE=creator-release.toml", "OWNER=example-garage", "TAG="+tag, "VERSION="+version)
		out, err := command.CombinedOutput()
		return string(out), err
	}
	for _, release := range [][2]string{{"v1.4.0-rc.1", ""}, {"v1.4.0", ""}, {"", "1.4.0"}} {
		if out, err := step(release[0], release[1]); err != nil {
			t.Fatalf("%q: %v\n%s", release, err, out)
		} else if strings.Contains(out, "::notice::"+release[0]+" is a pre-release") != strings.Contains(release[0], "-rc") {
			t.Fatalf("%q: %s", release, out)
		}
	}
	if out, err := step("v1.5.0", ""); err == nil || !strings.Contains(out, "mtmod catalog --tag v1.5.0") {
		t.Fatalf("published with a stale catalog: %v\n%s", err, out)
	}
	must(t, os.Remove(filepath.Join(source, "mtmod-catalog.json")))
	if out, err := step("v1.5.0", ""); err != nil || out != "" {
		t.Fatalf("without a catalog: %v %q", err, out)
	}
}

// A self-hosted runner of the caller could hand over any files. The job that
// signs therefore checks them itself, and where the other job ran.
func TestWorkflowSignsOnlyWhatItChecked(t *testing.T) {
	text := strings.ReplaceAll(string(read(t, "../../.github/workflows/mod-release.yml")), "\r\n", "\n")
	_, job, _ := strings.Cut(text, "\n  attest:\n")
	job, _, _ = strings.Cut(job, "\n  publish:\n")
	position := 0
	for _, step := range []string{
		"name: Check where the bundle was made", "uses: actions/download-artifact@", "name: Verify the release directory", "uses: actions/attest@",
	} {
		at := strings.Index(job, step)
		if at <= position {
			t.Fatalf("the attest job lacks %q, or has it too late", step)
		}
		position = at
	}
	if script := workflowStep(t, "Verify the release directory"); !strings.Contains(script, `release verify --directory "$RUNNER_TEMP/federation-release"`) {
		t.Fatal(script)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the workflow runs its scripts on Linux")
	}
	script := workflowStep(t, "Check where the bundle was made")
	bin := t.TempDir()
	// Answers like gh with --jq '.jobs[]'.
	must(t, os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho \"$@\" >&2\nprintf '%s\\n' \"$JOBS\"\n"), 0o755))
	const hosted = `{"name":"mods / Bundle and verify","runner_group_id":0,"runner_group_name":"GitHub Actions"}`
	const build = `{"name":"build","runner_group_id":1,"runner_group_name":"Default"}`
	for name, test := range map[string]struct {
		environment, jobs string
		ok                bool
	}{
		"hosted":                  {"github-hosted", build + "\n" + hosted, true},
		"no wrapping job name":    {"github-hosted", strings.Replace(hosted, "mods / ", "", 1), true},
		"says self-hosted":        {"self-hosted", hosted, false},
		"says nothing":            {"", hosted, false},
		"self-hosted":             {"github-hosted", strings.NewReplacer(":0", ":1", "GitHub Actions", "Default").Replace(hosted), false},
		"group with that name":    {"github-hosted", strings.Replace(hosted, ":0", ":7", 1), false},
		"self-hosted in a re-run": {"github-hosted", hosted + "\n" + strings.Replace(hosted, ":0", ":1", 1), false},
		"job is missing":          {"github-hosted", build, false},
		"no jobs":                 {"github-hosted", "", false},
	} {
		command := exec.Command("bash", "-c", script)
		command.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"GITHUB_REPOSITORY=author/mods", "GITHUB_RUN_ID=42", "ENVIRONMENT="+test.environment, "JOBS="+test.jobs)
		out, err := command.CombinedOutput()
		if (err == nil) != test.ok || !test.ok && !strings.Contains(string(out), "::error::") {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
		if test.ok && !strings.Contains(string(out), "repos/author/mods/actions/runs/42/jobs") {
			t.Errorf("%s asked for %s", name, out)
		}
	}
}
