// prepare materializes public example metadata and an ephemeral local test key.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
		panic("usage: prepare source-example temporary-directory")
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
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	defer clear(key)
	must(os.WriteFile(filepath.Join(dst, "signing.seed"), key.Seed(), 0600))
	id := sha256.Sum256(pub)
	keyID := hex.EncodeToString(id[:])
	b, err := os.ReadFile(filepath.Join(src, "creator-release.toml"))
	must(err)
	var spec map[string]any
	must(toml.Unmarshal(b, &spec))
	release := spec["release"].(map[string]any)
	release["commit"] = commit
	release["source_snapshot"] = commit
	spec["signing"].(map[string]any)["key_id"] = keyID
	b, err = toml.Marshal(spec)
	must(err)
	must(os.WriteFile(filepath.Join(dst, "creator-release.toml"), b, 0644))
	policy := map[string]any{"revision": 1, "keys": []any{map[string]any{"id": keyID, "repository": release["repository"], "publicKey": []byte(pub), "status": "active", "introducedRevision": 1}}}
	b, err = json.MarshalIndent(policy, "", "  ")
	must(err)
	must(os.WriteFile(filepath.Join(dst, "trusted-keyring.json"), b, 0644))
	b, err = os.ReadFile(filepath.Join(src, "motortown.toml"))
	must(err)
	must(os.WriteFile(filepath.Join(dst, "motortown.toml"), b, 0644))
	fmt.Println("Prepared inert artifact and ephemeral local trust policy")
}
