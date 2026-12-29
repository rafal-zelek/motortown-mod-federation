package release

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/filesystem"
)

// RequireCommittedRecipe fails unless the recipe matches the file committed at
// the checked-out HEAD, ignoring only CRLF/LF conversion. It reads the Git
// object store directly, so it needs no git executable.
func RequireCommittedRecipe(filename string) error {
	abs, err := filepath.Abs(filename)
	if err != nil {
		return err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return err
	}
	committed, err := committedBlob(abs)
	if err != nil {
		return fmt.Errorf("candidate recipe is not committed at HEAD: %w", err)
	}
	working, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("hash candidate recipe: %w", err)
	}
	lf := bytes.ReplaceAll(working, []byte("\r\n"), []byte("\n"))
	crlf := bytes.ReplaceAll(lf, []byte("\n"), []byte("\r\n"))
	for _, content := range [][]byte{working, lf, crlf} {
		if plumbing.ComputeHash(plumbing.BlobObject, content) == committed {
			return nil
		}
	}
	return fmt.Errorf("candidate recipe differs from the checked-out source commit")
}

// committedBlob returns the blob ID recorded at HEAD for a symlink-free path.
func committedBlob(path string) (plumbing.Hash, error) {
	none := plumbing.ZeroHash
	root, gitdir, err := lookupGitDir(filepath.Dir(path))
	if err != nil {
		return none, err
	}
	head, err := readCheckoutHead(gitdir)
	if err != nil {
		return none, err
	}
	// plumbing.NewHash silently truncates, so reject SHA-256 repositories.
	if len(head) != 2*len(none) {
		return none, fmt.Errorf("unsupported Git object format")
	}
	dirs, err := checkoutGitDirs(gitdir)
	if err != nil {
		return none, err
	}
	// Linked worktrees keep objects in the common directory, listed last.
	store := filesystem.NewStorage(osfs.New(dirs[len(dirs)-1]), cache.NewObjectLRUDefault())
	defer store.Close()
	commit, err := object.GetCommit(store, plumbing.NewHash(head))
	if err != nil {
		return none, fmt.Errorf("read commit %s: %w", head, err)
	}
	tree, err := commit.Tree()
	if err != nil {
		return none, fmt.Errorf("read tree of %s: %w", head, err)
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return none, err
	}
	entry, err := tree.FindEntry(filepath.ToSlash(relative))
	if err != nil {
		return none, fmt.Errorf("find %s: %w", filepath.ToSlash(relative), err)
	}
	if entry.Mode != filemode.Regular && entry.Mode != filemode.Executable && entry.Mode != filemode.Deprecated {
		return none, fmt.Errorf("%s is not a regular file", filepath.ToSlash(relative))
	}
	return entry.Hash, nil
}
