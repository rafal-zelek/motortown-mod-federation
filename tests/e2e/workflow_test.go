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
