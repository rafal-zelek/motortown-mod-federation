package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequireCommittedRecipeWithoutGit(t *testing.T) {
	const content = "[mod]\nid = \"acme.test\"\n"
	work := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		command := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "core.autocrlf=false"}, args...)...)
		command.Dir = dir
		if body, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, body)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	origin := filepath.Join(work, "origin")
	write(filepath.Join(origin, "mods/a/recipe.toml"), content)
	write(filepath.Join(origin, "crlf.toml"), strings.ReplaceAll(content, "\n", "\r\n"))
	git(origin, "init", "-q")
	git(origin, "add", ".")
	git(origin, "commit", "-qm", "first")
	write(filepath.Join(origin, "other"), "second commit\n")
	git(origin, "add", ".")
	git(origin, "commit", "-qm", "second")

	shallow := filepath.Join(work, "shallow")
	git(work, "clone", "-q", "--depth=1", "file://"+filepath.ToSlash(origin), shallow)
	git(shallow, "repack", "-adq")
	linked := filepath.Join(work, "linked")
	git(origin, "worktree", "add", "-q", "--detach", linked)
	broken := filepath.Join(work, "broken")
	git(work, "clone", "-q", "--no-hardlinks", origin, broken)

	t.Setenv("PATH", t.TempDir())
	for name, root := range map[string]string{"loose": origin, "shallow packed": shallow, "detached worktree": linked} {
		t.Run(name, func(t *testing.T) {
			recipe := filepath.Join(root, "mods/a/recipe.toml")
			for _, ok := range []string{content, strings.ReplaceAll(content, "\n", "\r\n")} {
				write(recipe, ok)
				if err := RequireCommittedRecipe(recipe); err != nil {
					t.Fatalf("rejected committed recipe: %v", err)
				}
			}
			// The reverse conversion: committed with CRLF, checked out with LF.
			write(filepath.Join(root, "crlf.toml"), content)
			if err := RequireCommittedRecipe(filepath.Join(root, "crlf.toml")); err != nil {
				t.Fatalf("rejected LF copy: %v", err)
			}
			for _, changed := range []string{content + "# change\n", strings.ReplaceAll(content, "\n", "\r"), content + "\r"} {
				write(recipe, changed)
				if err := RequireCommittedRecipe(recipe); err == nil || !strings.Contains(err.Error(), "differs from the checked-out source commit") {
					t.Fatalf("accepted %q: %v", changed, err)
				}
			}
			untracked := filepath.Join(root, "mods/a/untracked.toml")
			write(untracked, content)
			if err := RequireCommittedRecipe(untracked); err == nil || !strings.Contains(err.Error(), "not committed at HEAD") {
				t.Fatalf("accepted untracked recipe: %v", err)
			}
		})
	}
	t.Run("missing objects", func(t *testing.T) {
		if err := os.RemoveAll(filepath.Join(broken, ".git/objects")); err != nil {
			t.Fatal(err)
		}
		if err := RequireCommittedRecipe(filepath.Join(broken, "mods/a/recipe.toml")); err == nil || !strings.Contains(err.Error(), "not committed at HEAD") {
			t.Fatalf("accepted unreadable commit: %v", err)
		}
	})
}
