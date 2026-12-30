package install

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

type MetadataFile struct {
	Path           string
	Data           []byte
	Delete         bool
	ExpectedSHA256 *string
}

type Transaction struct {
	permitted map[string]bool
	ctx       context.Context
	root      string
	control   string
	lock      *os.File
	work      string
	plan      *plan
	kept      []string
	// Label is stored in the journal: what this transaction changes.
	Label string
	// InPlace replaces only the changed files of an owned directory, not the
	// whole directory. A running game may keep another file in it open, which on
	// Windows stops a move of the directory. Prepare fails with InUseError if a
	// file that has to change is open itself.
	InPlace bool
}

// ErrBusy means that another process changes the same target.
var ErrBusy = errors.New("another installer is changing this folder")

const journalName = "journal.json"

type journal struct {
	Label   string `json:",omitempty"`
	Count   int
	ID      string
	Phase   string
	Entries []journalEntry
	Parents []string
}

type journalEntry struct {
	Path     string
	Stage    string
	Backup   string
	Recovery string
	StateDir string
	Existing bool
	Delete   bool
}

func targetRoot(target Target) (string, error) {
	if target.Root == "" {
		return "", fmt.Errorf("target root is required")
	}
	root, err := filepath.Abs(target.Root)
	if err != nil {
		return "", err
	}
	if err := checkPath(root); err != nil {
		return "", err
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("target %q must be an existing directory", root)
	}
	return root, nil
}

func checkPath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("invalid absolute path %q", path)
	}
	// Validate ancestors first, since lstat of a descendant can follow a parent link.
	var components []string
	for current := path; ; current = filepath.Dir(current) {
		components = append(components, current)
		if current == filepath.Dir(current) {
			break
		}
	}
	for i := len(components) - 1; i >= 0; i-- {
		info, err := os.Lstat(components[i])
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink at %q", components[i])
		}
		if i > 0 && !info.IsDir() {
			return fmt.Errorf("ancestor %q is not a directory", components[i])
		}
	}
	return nil
}

func Begin(ctx context.Context, target Target, metadataPaths ...string) (*Transaction, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := targetRoot(target)
	if err != nil {
		return nil, err
	}
	control := filepath.Join(root, ".mtpm")
	if err := checkPath(control); err != nil {
		return nil, err
	}
	if err := makePrivateDir(control); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err := privateControl(control); err != nil {
		return nil, err
	}
	if err := syncDir(root); err != nil {
		return nil, err
	}
	permitted := make(map[string]bool, len(metadataPaths))
	for _, path := range metadataPaths {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if absolute == filepath.Dir(absolute) {
			return nil, fmt.Errorf("metadata cannot replace a filesystem root")
		}
		permitted[absolute] = true
	}
	lockPath := filepath.Join(control, "lock")
	if err := checkPath(lockPath); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(lockPath); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid transaction lock at %q", lockPath)
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(lock); err != nil {
		lock.Close()
		return nil, fmt.Errorf("%w: %w", ErrBusy, err)
	}
	tx := &Transaction{ctx: ctx, root: root, control: control, lock: lock, permitted: permitted}
	if err := tx.recover(); err != nil {
		tx.Close()
		return nil, err
	}
	tx.work = filepath.Join(control, "work")
	if err := os.RemoveAll(tx.work); err != nil {
		tx.Close()
		return nil, err
	}
	return tx, nil
}

func (tx *Transaction) Close() error {
	if tx.lock == nil {
		return nil
	}
	var err error
	if tx.work != "" {
		err = os.RemoveAll(tx.work)
	}
	err = errors.Join(err, tx.lock.Close())
	tx.lock = nil
	return err
}

func (tx *Transaction) Prepare(packages []Package, remove []string, index ownership.Index) (ownership.Index, []string, error) {
	if tx.lock == nil || tx.plan != nil {
		return ownership.Index{}, nil, fmt.Errorf("transaction cannot be prepared")
	}
	if err := os.Mkdir(tx.work, 0700); err != nil {
		return ownership.Index{}, nil, err
	}
	p := newPlan(tx.ctx, tx.root, tx.work)
	p.inPlace = tx.InPlace
	p.operator = slices.Sorted(maps.Keys(tx.permitted))
	updated, warnings, err := p.prepare(packages, remove, index)
	if err == nil {
		tx.plan, tx.kept = p, p.kept
	}
	return updated, warnings, err
}

// Kept lists the changed or unowned files that the prepared removal leaves in
// the target.
func (tx *Transaction) Kept() []string { return tx.kept }

// Changed lists what the prepared transaction writes or deletes, relative to the
// target. A replaced directory is one entry.
func (tx *Transaction) Changed() []string {
	var names []string
	if tx.plan != nil {
		for _, change := range tx.plan.changes {
			if relative, err := filepath.Rel(tx.root, change.Path); err == nil {
				names = append(names, filepath.ToSlash(relative))
			}
		}
	}
	return names
}

// Interruption is a transaction that did not finish.
type Interruption struct {
	Label string
	// Committed means that all changes were made and only cleaning up is left.
	// Otherwise a recovery restores what was there before.
	Committed bool
}

// Interrupted reports an unfinished transaction without changing anything, or
// nil. Begin recovers it. ErrBusy means that its process still runs.
func Interrupted(target Target) (*Interruption, error) {
	root, err := targetRoot(target)
	if err != nil {
		return nil, err
	}
	control := filepath.Join(root, ".mtpm")
	name := filepath.Join(control, journalName)
	if err := checkPath(name); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(name)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(control, "lock"), os.O_RDWR, 0600)
	if err == nil {
		defer lock.Close()
		if err := lockFile(lock); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrBusy, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	// It may have finished before the lock was taken.
	if data, err = os.ReadFile(name); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var j journal
	// Begin reports an unreadable journal; here it is just not finished.
	_ = json.Unmarshal(data, &j)
	return &Interruption{Label: j.Label, Committed: j.Phase == "committed"}, nil
}

// RemoveEmptyParents removes the directories that the removal of paths left
// empty. It never removes anything else.
func (tx *Transaction) RemoveEmptyParents(paths []string) {
	for _, name := range paths {
		for parent := path.Dir(name); parent != "." && parent != "/"; parent = path.Dir(parent) {
			directory, err := ownership.SafePath(tx.root, parent)
			if err != nil || parent == ownership.DataRoot {
				break
			}
			if info, err := os.Lstat(directory); err == nil && !info.IsDir() {
				break
			} else if err == nil && os.Remove(directory) != nil {
				break
			}
		}
	}
}

// EnsureDataDirs creates the missing data directory of each mod. The content
// belongs to the mod and the operator: mtpm never claims, changes or removes it.
func (tx *Transaction) EnsureDataDirs(ids []string) error {
	if tx.lock == nil {
		return fmt.Errorf("transaction is closed")
	}
	for _, id := range ids {
		if strings.Contains(id, "/") {
			return fmt.Errorf("invalid mod id %q", id)
		}
		target, err := ownership.SafePath(tx.root, ownership.DataRoot+"/"+id)
		if err != nil {
			return err
		}
		// Same mode as the directories created for mtmod/config. An existing
		// directory keeps the mode its operator gave it.
		if err := os.MkdirAll(target, 0755); err != nil {
			return fmt.Errorf("data directory of %s: %w", id, err)
		}
	}
	return nil
}

// HasPackageChanges reports whether the prepared transaction changes package
// files, before caller-supplied profile metadata is added at commit.
func (tx *Transaction) HasPackageChanges() (bool, error) {
	if tx.plan == nil {
		return false, fmt.Errorf("missing prepared transaction")
	}
	for _, change := range tx.plan.changes {
		if change.Source == "" || change.ExpectedSnapshot == nil {
			return true, nil
		}
		snapshot, err := snapshotPath(change.Source)
		if err != nil {
			return false, err
		}
		if snapshot != *change.ExpectedSnapshot {
			return true, nil
		}
	}
	return false, nil
}

func (tx *Transaction) Commit(metadata []MetadataFile) error {
	if tx.lock == nil || tx.plan == nil {
		return fmt.Errorf("missing prepared transaction")
	}
	var deleted []string
	if tx.InPlace {
		for _, change := range tx.plan.changes {
			if relative, err := filepath.Rel(tx.root, change.Path); err == nil && change.Delete {
				deleted = append(deleted, filepath.ToSlash(relative))
			}
		}
	}
	if err := tx.ctx.Err(); err != nil {
		return err
	}
	plan := tx.plan
	tx.plan = nil
	changes := append([]change(nil), plan.changes...)
	for _, file := range metadata {
		absolute, err := filepath.Abs(file.Path)
		if err != nil {
			return err
		}
		if err := tx.checkScope(absolute); err != nil {
			return err
		}
		changes = append(changes, change{Path: absolute, Data: file.Data, Delete: file.Delete, Mode: 0600, ExpectedSHA256: file.ExpectedSHA256})
	}
	if len(changes) == 0 {
		return nil
	}
	j, err := tx.makeJournal(changes)
	if err != nil {
		return err
	}
	if err := tx.writeJournal(j); err != nil {
		return err
	}
	commitErr := tx.activate(j, changes)
	if commitErr != nil {
		if err := tx.recover(); err != nil {
			return errors.Join(commitErr, fmt.Errorf("transaction recovery: %w", err))
		}
		return commitErr
	}
	if err := tx.recover(); err != nil {
		return err
	}
	tx.RemoveEmptyParents(deleted)
	return nil
}

func (tx *Transaction) checkScope(path string) error {
	if path == filepath.Join(tx.control, "ownership.json") {
		return nil
	}
	if within(tx.control, path) || within(path, tx.control) {
		return fmt.Errorf("reserved transaction path %q", path)
	}
	if strings.HasPrefix(path, strings.TrimRight(tx.root, string(filepath.Separator))+string(filepath.Separator)) || tx.permitted[path] {
		return nil
	}
	return fmt.Errorf("transaction path %q is outside the target and authorized metadata", path)
}

func within(root, path string) bool {
	root = ownership.Fold(root)
	path = ownership.Fold(path)
	return root == path || strings.HasPrefix(path, strings.TrimRight(root, string(filepath.Separator))+string(filepath.Separator))
}

func verifyExpected(change change) error {
	if change.ExpectedSnapshot != nil {
		snapshot, err := snapshotPath(change.Path)
		if err != nil {
			return err
		}
		if snapshot != *change.ExpectedSnapshot {
			return fmt.Errorf("changed binary target %q", change.Path)
		}
	}
	if change.ExpectedSHA256 == nil {
		return nil
	}
	info, err := os.Lstat(change.Path)
	if os.IsNotExist(err) && *change.ExpectedSHA256 == "" {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("changed file at %q", change.Path)
	}
	actual, err := ownership.HashFile(change.Path)
	if err != nil {
		return err
	}
	if actual != *change.ExpectedSHA256 {
		return fmt.Errorf("changed file at %q", change.Path)
	}
	return nil
}

func (tx *Transaction) makeJournal(changes []change) (journal, error) {
	j := journal{Phase: "staging", Label: tx.Label}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return j, err
	}
	j.ID = hex.EncodeToString(nonce[:])
	paths := make(map[string]bool, len(changes))
	for _, change := range changes {
		folded := ownership.Fold(change.Path)
		if paths[folded] {
			return j, fmt.Errorf("multiple changes at %q", change.Path)
		}
		paths[folded] = true
	}
	parents := make(map[string]bool)
	for i, change := range changes {
		if err := tx.checkScope(change.Path); err != nil {
			return j, err
		}
		if err := checkPath(change.Path); err != nil {
			return j, err
		}
		for parent := filepath.Dir(change.Path); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
			if paths[ownership.Fold(parent)] {
				return j, fmt.Errorf("overlapping transaction path %q", change.Path)
			}
		}
		if err := verifyExpected(change); err != nil {
			return j, err
		}
		info, err := os.Lstat(change.Path)
		exists := err == nil
		if err != nil && !os.IsNotExist(err) {
			return j, err
		}
		if exists && !info.Mode().IsRegular() && !info.IsDir() {
			return j, fmt.Errorf("unsupported target type at %q", change.Path)
		}
		if exists && info.IsDir() && change.Source == "" && !change.Delete {
			return j, fmt.Errorf("expected a file at %q", change.Path)
		}
		if exists && change.Source != "" {
			source, err := os.Stat(change.Source)
			if err != nil {
				return j, err
			}
			if source.IsDir() != info.IsDir() {
				return j, fmt.Errorf("cannot change the type of %q", change.Path)
			}
		}
		parent := filepath.Dir(change.Path)
		if !change.Delete {
			for ; ; parent = filepath.Dir(parent) {
				_, err := os.Stat(parent)
				if err == nil {
					break
				}
				if !os.IsNotExist(err) {
					return j, err
				}
				parents[parent] = true
			}
		}
		if change.Delete && !exists {
			j.Entries = append(j.Entries, journalEntry{Path: change.Path, Delete: true})
			continue
		}
		state := filepath.Join(parent, fmt.Sprintf(".mtpm-%s-%d", j.ID, i))
		if _, err := os.Lstat(state); !os.IsNotExist(err) {
			return j, fmt.Errorf("transaction path already exists: %q", state)
		}
		j.Entries = append(j.Entries, journalEntry{
			Path: change.Path, StateDir: state, Stage: filepath.Join(state, "new"),
			Backup: filepath.Join(state, "old"), Recovery: filepath.Join(state, "recovery"),
			Existing: exists, Delete: change.Delete,
		})
	}
	for parent := range parents {
		j.Parents = append(j.Parents, parent)
	}
	sort.Strings(j.Parents)
	return j, nil
}

func (tx *Transaction) activate(j journal, changes []change) error {
	for i, entry := range j.Entries {
		if err := tx.ctx.Err(); err != nil {
			return err
		}
		if entry.StateDir == "" {
			continue
		}
		if err := checkPath(entry.Path); err != nil {
			return err
		}
		if err := makePrivateDir(entry.StateDir); err != nil {
			return err
		}
		if entry.Existing {
			if err := copyPath(tx.ctx, entry.Path, entry.Backup); err != nil {
				return err
			}
			if !entry.Delete {
				info, err := os.Stat(entry.Backup)
				if err != nil {
					return err
				}
				if info.IsDir() && hasDirectoryExchange {
					// Test the filesystem's exchange support before activating any path.
					probeA, probeB := filepath.Join(entry.StateDir, "probe-a"), filepath.Join(entry.StateDir, "probe-b")
					if err := os.Mkdir(probeA, 0700); err != nil {
						return err
					}
					if err := os.Mkdir(probeB, 0700); err != nil {
						return err
					}
					if err := exchangeDirs(probeA, probeB); err != nil {
						return fmt.Errorf("atomic directory replacement at %q: %w", entry.Path, err)
					}
				}
			}
		}
		if !entry.Delete {
			change := changes[i]
			if change.Source != "" {
				if err := copyPath(tx.ctx, change.Source, entry.Stage); err != nil {
					return err
				}
			} else if err := writeNew(entry.Stage, change.Data, change.Mode); err != nil {
				return err
			}
		}
		if err := syncDir(entry.StateDir); err != nil {
			return err
		}
		if err := syncDir(filepath.Dir(entry.StateDir)); err != nil {
			return err
		}
	}
	j.Phase = "activating"
	if err := tx.writeJournal(j); err != nil {
		return err
	}
	for _, parent := range j.Parents {
		if err := checkPath(parent); err != nil {
			return err
		}
		if err := os.Mkdir(parent, 0755); err != nil {
			return err
		}
		if err := syncDir(filepath.Dir(parent)); err != nil {
			return err
		}
	}
	for i, entry := range j.Entries {
		if err := tx.ctx.Err(); err != nil {
			return err
		}
		if entry.StateDir == "" {
			continue
		}
		if err := checkPath(entry.Path); err != nil {
			return err
		}
		if err := verifyExpected(changes[i]); err != nil {
			return err
		}
		j.Count = i + 1
		if err := tx.writeJournal(j); err != nil {
			return err
		}
		if entry.Delete {
			// Move the entire old path at once. The durable copy stays available for recovery.
			if err := renamePath(entry.Path, entry.Stage); err != nil {
				return err
			}
		} else if err := replace(entry.Stage, entry.Path); err != nil {
			return err
		}
		if err := syncDir(filepath.Dir(entry.Path)); err != nil {
			return err
		}
		if err := syncDir(entry.StateDir); err != nil {
			return err
		}
	}
	j.Phase = "committed"
	return tx.writeJournal(j)
}

func (tx *Transaction) writeJournal(j journal) error {
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(tx.control, "journal-")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	_, writeErr := temporary.Write(data)
	syncErr := temporary.Sync()
	if err := errors.Join(writeErr, syncErr, temporary.Close()); err != nil {
		return err
	}
	if err := renamePath(name, filepath.Join(tx.control, journalName)); err != nil {
		return err
	}
	return syncDir(tx.control)
}

func (tx *Transaction) recover() error {
	journalPath := filepath.Join(tx.control, journalName)
	if err := checkPath(journalPath); err != nil {
		return err
	}
	data, err := os.ReadFile(journalPath)
	if os.IsNotExist(err) {
		return tx.cleanJournalTemps()
	}
	if err != nil {
		return err
	}
	var j journal
	if err := json.Unmarshal(data, &j); err != nil {
		return fmt.Errorf("invalid transaction journal: %w", err)
	}
	if err := tx.validateJournal(j); err != nil {
		return err
	}
	switch j.Phase {
	case "activating":
		for i := j.Count - 1; i >= 0; i-- {
			entry := j.Entries[i]
			if entry.StateDir == "" {
				continue
			}
			if err := checkPath(entry.Path); err != nil {
				return err
			}
			if err := checkPath(entry.StateDir); err != nil {
				return err
			}
			if entry.Existing {
				if err := checkPath(entry.Backup); err != nil {
					return err
				}
				for _, disposable := range []string{entry.Recovery, entry.Recovery + "-displaced"} {
					if err := os.RemoveAll(disposable); err != nil {
						return err
					}
				}
				if err := copyPath(context.Background(), entry.Backup, entry.Recovery); err != nil {
					return err
				}
				if err := replace(entry.Recovery, entry.Path); err != nil {
					return err
				}
				if err := syncDir(entry.StateDir); err != nil {
					return err
				}
			} else if err := os.RemoveAll(entry.Path); err != nil {
				return err
			}
			if err := syncExistingAncestor(filepath.Dir(entry.Path)); err != nil {
				return err
			}
		}
		for i := len(j.Parents) - 1; i >= 0; i-- {
			parent := j.Parents[i]
			if err := checkPath(parent); err != nil {
				return err
			}
			if err := os.Remove(parent); err != nil && !os.IsNotExist(err) {
				return err
			}
			if err := syncExistingAncestor(filepath.Dir(parent)); err != nil {
				return err
			}
		}
		j.Phase = "aborted"
		if err := tx.writeJournal(j); err != nil {
			return err
		}
	case "staging", "committed", "aborted":
	default:
		return fmt.Errorf("invalid transaction journal phase %q", j.Phase)
	}
	for _, entry := range j.Entries {
		if entry.StateDir == "" {
			continue
		}
		if err := checkPath(entry.StateDir); err != nil {
			return err
		}
		if err := os.RemoveAll(entry.StateDir); err != nil {
			return err
		}
		if err := syncDir(filepath.Dir(entry.StateDir)); err != nil {
			return err
		}
	}
	if err := os.Remove(journalPath); err != nil {
		return err
	}
	if err := syncDir(tx.control); err != nil {
		return err
	}
	return tx.cleanJournalTemps()
}

func (tx *Transaction) cleanJournalTemps() error {
	matches, err := filepath.Glob(filepath.Join(tx.control, "journal-*"))
	if err != nil {
		return err
	}
	for _, path := range matches {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

func (tx *Transaction) validateJournal(j journal) error {
	if j.Count < 0 || j.Count > len(j.Entries) {
		return fmt.Errorf("invalid transaction journal operation count")
	}
	if _, err := hex.DecodeString(j.ID); err != nil || len(j.ID) != 32 {
		return fmt.Errorf("invalid transaction ID")
	}
	parentPaths := make(map[string]bool)
	for i, entry := range j.Entries {
		if err := tx.checkScope(entry.Path); err != nil {
			return err
		}
		if !filepath.IsAbs(entry.Path) || filepath.Clean(entry.Path) != entry.Path || entry.Path == filepath.Dir(entry.Path) {
			return fmt.Errorf("invalid journal target path")
		}
		if entry.StateDir == "" {
			if !entry.Delete || entry.Existing {
				return fmt.Errorf("invalid journal operation")
			}
			continue
		}
		expected := fmt.Sprintf(".mtpm-%s-%d", j.ID, i)
		if !filepath.IsAbs(entry.StateDir) || filepath.Clean(entry.StateDir) != entry.StateDir ||
			filepath.Base(entry.StateDir) != expected || !within(filepath.Dir(entry.StateDir), filepath.Dir(entry.Path)) ||
			entry.Stage != filepath.Join(entry.StateDir, "new") || entry.Backup != filepath.Join(entry.StateDir, "old") || entry.Recovery != filepath.Join(entry.StateDir, "recovery") {
			return fmt.Errorf("invalid journal staging location")
		}
		for parent := filepath.Dir(entry.Path); parent != filepath.Dir(entry.StateDir); parent = filepath.Dir(parent) {
			parentPaths[parent] = true
		}
	}
	for _, parent := range j.Parents {
		if !parentPaths[parent] {
			return fmt.Errorf("invalid journal parent %q", parent)
		}
	}
	return nil
}

func syncExistingAncestor(path string) error {
	for {
		err := syncDir(path)
		if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return err
		}
		path = parent
	}
}

func writeNew(path string, data []byte, mode fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	return errors.Join(writeErr, f.Chmod(mode), f.Sync(), f.Close())
}

func copyPath(ctx context.Context, source, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.Mkdir(target, 0700); err != nil {
			return err
		}
		files, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, file := range files {
			if err := copyPath(ctx, filepath.Join(source, file.Name()), filepath.Join(target, file.Name())); err != nil {
				return err
			}
		}
		if err := os.Chmod(target, info.Mode().Perm()); err != nil {
			return err
		}
		if err := os.Chtimes(target, info.ModTime(), info.ModTime()); err != nil {
			return err
		}
		return syncDir(target)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("special file at %q", source)
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, contextReader{ctx, input})
	return errors.Join(copyErr, output.Chmod(info.Mode().Perm()), os.Chtimes(target, info.ModTime(), info.ModTime()), output.Sync(), output.Close())
}

func replace(source, target string) error {
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if sourceInfo.IsDir() {
		if targetInfo, err := os.Lstat(target); err == nil {
			if !targetInfo.IsDir() {
				return fmt.Errorf("expected directory at %q", target)
			}
			return exchangeDirs(source, target)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return renamePath(source, target)
}

func Apply(ctx context.Context, archive VerifiedArchive, target Target, values ConfigValues) (ownership.Index, error) {
	tx, err := Begin(ctx, target)
	if err != nil {
		return ownership.Index{}, err
	}
	defer tx.Close()
	metadata := filepath.Join(tx.control, "ownership.json")
	if err := checkPath(metadata); err != nil {
		return ownership.Index{}, err
	}
	index, err := ownership.Load(metadata)
	if err != nil {
		return ownership.Index{}, err
	}
	next, _, err := tx.Prepare([]Package{{Archive: archive, Config: values}}, nil, index)
	if err != nil {
		return ownership.Index{}, err
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return ownership.Index{}, err
	}
	return next, tx.Commit([]MetadataFile{{Path: metadata, Data: raw}})
}

func Uninstall(ctx context.Context, index ownership.Index, target Target) error {
	tx, err := Begin(ctx, target)
	if err != nil {
		return err
	}
	defer tx.Close()
	ids := make(map[string]struct{})
	for _, claim := range index.Claims {
		ids[claim.Package] = struct{}{}
	}
	next, _, err := tx.Prepare(nil, unionKeys(ids, ids), index)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return tx.Commit([]MetadataFile{{Path: filepath.Join(tx.control, "ownership.json"), Data: raw}})
}
