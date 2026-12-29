// prepare materializes the low-level package fixture.
package main

import (
	"fmt"
	"github.com/pelletier/go-toml/v2"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	if len(os.Args) != 3 {
		panic("usage: prepare fixture temporary-directory")
	}
	src, dst := os.Args[1], os.Args[2]
	head, err := exec.Command("git", "rev-parse", "--verify", "HEAD").Output()
	must(err)
	commit := strings.TrimSpace(string(head))
	must(filepath.WalkDir(filepath.Join(src, "dist"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0644)
	}))
	b, err := os.ReadFile(filepath.Join(src, "creator-release.toml"))
	must(err)
	var spec map[string]any
	must(toml.Unmarshal(b, &spec))
	release := spec["release"].(map[string]any)
	release["commit"] = commit
	release["source_snapshot"] = commit
	b, err = toml.Marshal(spec)
	must(err)
	must(os.WriteFile(filepath.Join(dst, "creator-release.toml"), b, 0644))
	fmt.Println("Prepared inert package")
}
