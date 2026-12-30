package client

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// FileState compares the files of a mod with the record of its install.
type FileState string

const (
	FilesOK FileState = "ok"
	// FilesChanged: some files are missing or changed. Install the same version
	// again; it restores missing files, and refuses while changed ones are there.
	FilesChanged FileState = "changed"
	// FilesMissing: the mod is recorded, but the game folder has none of it, as
	// after a reinstall of the game. Install the same version again.
	FilesMissing FileState = "missing"
	// FilesUnrecorded: the game folder has the mod, but Options.Dir lost its
	// record, so the version is unknown. Install or remove it.
	FilesUnrecorded FileState = "unrecorded"
)

// FileChange is one difference. Added files inside a mod's folder, such as its
// logs, do not affect the FileState.
type FileChange struct {
	Path string         `json:"path"`
	Kind FileChangeKind `json:"kind"`
}

type FileChangeKind string

const (
	FileMissing  FileChangeKind = "missing"
	FileModified FileChangeKind = "modified"
	FileAdded    FileChangeKind = "added"
)

type InstalledMod struct {
	ID string `json:"id"`
	// Version and all below it are empty for FilesUnrecorded.
	Version      string `json:"version"`
	Repository   string `json:"repository"`
	RepositoryID string `json:"repositoryId"`
	Tag          string `json:"tag"`
	SHA256       string `json:"sha256"`
	// Scan is the accepted result.
	Scan ScanState `json:"scan"`
	// Dependency means that it is there only because of NeededBy.
	Dependency bool         `json:"dependency"`
	NeededBy   []string     `json:"neededBy,omitempty"`
	State      FileState    `json:"state"`
	Files      []FileChange `json:"files,omitempty"`
	// GameChanged means that the game program is not the one that the mod was
	// installed for.
	GameChanged bool `json:"gameChanged"`
}

// Reinstall is the change that puts back the installed version.
func (m InstalledMod) Reinstall() Change {
	return Change{Repository: m.Repository, RepositoryID: m.RepositoryID, Mod: m.ID, Version: m.Version, Tag: m.Tag}
}

// Interrupted is a change that did not finish.
type Interrupted struct {
	// Mod is what was being changed, if it is known.
	Mod string `json:"mod"`
	// Complete means that Repair only has to clean up. Otherwise it puts back
	// what was there before.
	Complete bool `json:"complete"`
}

// Loader is the UE4SS that this package installed.
type Loader struct {
	Installed bool         `json:"installed"`
	Files     []FileChange `json:"files,omitempty"`
}

type Status struct {
	Mods   []InstalledMod `json:"mods"`
	Loader Loader         `json:"loader"`
	// Interrupted is nil if nothing was interrupted. Call Repair otherwise.
	Interrupted *Interrupted `json:"interrupted,omitempty"`
	// Busy means that another program changes the folder right now, so the rest
	// may be out of date.
	Busy bool `json:"busy"`
	// ForeignFiles belong to a mod loader that this package did not install.
	ForeignFiles []string `json:"foreignFiles,omitempty"`
	GameRunning  bool     `json:"gameRunning"`
	// GameSHA256 identifies the build of the game. It is empty if the folder has
	// no game program.
	GameSHA256 string `json:"gameSha256"`
	// ManagedBy is the settings file of another installation that manages the
	// folder. Mods is then empty.
	ManagedBy string `json:"managedBy,omitempty"`

	index commands.Installed
}

// Mod returns an installed mod.
func (s *Status) Mod(id string) (InstalledMod, bool) {
	i := slices.IndexFunc(s.Mods, func(m InstalledMod) bool { return m.ID == id })
	if i < 0 {
		return InstalledMod{}, false
	}
	return s.Mods[i], true
}

// NeedsRepair reports whether a player should repair something before starting
// the game.
func (s *Status) NeedsRepair() bool {
	return s.Interrupted != nil || slices.ContainsFunc(s.Loader.Files, damaged) ||
		slices.ContainsFunc(s.Mods, func(m InstalledMod) bool { return m.State == FilesChanged || m.State == FilesMissing })
}

func damaged(change FileChange) bool { return change.Kind != FileAdded }

// Status compares the records with the game folder root, the one that contains
// MotorTown. It changes nothing and uses no network.
//
// Kinds: NotGameFolder, Canceled, Failed.
func (c *Client) Status(ctx context.Context, root string) (*Status, error) {
	if err := canceled(ctx); err != nil {
		return nil, err
	}
	root, err := gameRoot(root)
	if err != nil {
		return nil, err
	}
	status := &Status{}
	pending, err := install.Interrupted(install.Target{Root: root})
	switch {
	case isBusy(err):
		status.Busy = true
	case err != nil:
		return nil, localError(err)
	case pending != nil:
		status.Interrupted = &Interrupted{pending.Label, pending.Committed}
	}
	if status.GameRunning, err = c.running(); err != nil {
		return nil, localError(err)
	}
	if status.GameSHA256, err = c.exe.hash(root); err != nil {
		return nil, localError(err)
	}
	installed, err := c.service(root).InspectDirect(c.profile())
	if err != nil {
		return nil, localError(err)
	}
	status.index = installed
	index := installed.Index
	if status.ManagedBy = installed.Owner; status.ManagedBy != "" {
		return status, nil
	}
	if status.ForeignFiles, err = commands.ForeignLoader(root, index); err != nil {
		return nil, localError(err)
	}
	drift, err := ownership.Changes(root, index)
	if err != nil {
		return nil, localError(err)
	}
	if err := canceled(ctx); err != nil {
		return nil, err
	}
	changes := make(map[string][]FileChange)
	for _, change := range drift {
		kind := FileModified
		switch change.Kind {
		case ownership.Missing:
			kind = FileMissing
		case ownership.Added:
			kind = FileAdded
		}
		if entry := (FileChange{change.Path, kind}); !slices.Contains(changes[change.Package], entry) {
			changes[change.Package] = append(changes[change.Package], entry)
		}
	}
	paths := make(map[string]map[string]bool)
	for _, claim := range index.Claims {
		if claim.Kind == ownership.Directory {
			continue
		}
		if paths[claim.Package] == nil {
			paths[claim.Package] = make(map[string]bool)
		}
		paths[claim.Package][claim.Path] = true
	}
	claimed := installed.Claimed()
	status.Loader = Loader{slices.ContainsFunc(index.Claims, func(c ownership.Claim) bool { return c.Package == commands.RuntimePackage }), changes[commands.RuntimePackage]}
	for _, entry := range installed.Lock.Packages {
		mod := InstalledMod{
			ID: entry.ID, Version: entry.Version, Repository: resolver.RepositoryName(entry.Source), RepositoryID: entry.SourceRepositoryID,
			Tag: entry.Release, SHA256: entry.SHA256, Scan: ScanState(entry.Scan), State: FilesOK, Files: changes[entry.ID],
			GameChanged: entry.ClientEXESHA256 != "" && status.GameSHA256 != "" && entry.ClientEXESHA256 != status.GameSHA256,
		}
		_, wanted := installed.Project.Dependencies[entry.ID]
		mod.Dependency = !wanted
		for _, other := range installed.Lock.Packages {
			for _, needed := range other.DependsOn {
				if name, _, _ := strings.Cut(needed, "@"); name == entry.ID {
					mod.NeededBy = append(mod.NeededBy, other.ID)
				}
			}
		}
		missing := 0
		for _, change := range mod.Files {
			if change.Kind == FileMissing && paths[entry.ID][change.Path] {
				missing++
			}
			if damaged(change) {
				mod.State = FilesChanged
			}
		}
		if !slices.Contains(claimed, entry.ID) || missing > 0 && missing == len(paths[entry.ID]) {
			mod.State = FilesMissing
		}
		status.Mods = append(status.Mods, mod)
	}
	for _, id := range claimed {
		if _, recorded := installed.Locked(id); !recorded {
			status.Mods = append(status.Mods, InstalledMod{ID: id, State: FilesUnrecorded, Files: changes[id]})
		}
	}
	slices.SortFunc(status.Mods, func(a, b InstalledMod) int { return strings.Compare(a.ID, b.ID) })
	return status, nil
}

// folderBlockers lists what stops every change of the folder.
func (s *Status) folderBlockers() []Blocker {
	var blockers []Blocker
	if s.GameRunning {
		blockers = append(blockers, Blocker{Kind: KindGameRunning})
	}
	if s.Interrupted != nil {
		blockers = append(blockers, Blocker{Kind: KindInterrupted, Mod: s.Interrupted.Mod})
	}
	if s.ManagedBy != "" {
		blockers = append(blockers, Blocker{Kind: KindManagedElsewhere, Owner: s.ManagedBy})
	}
	return blockers
}

// RepairResult says what Repair found.
type RepairResult struct {
	// Interrupted is nil if there was nothing to finish or undo.
	Interrupted *Interrupted
	// Status is that after the repair. Mods with FilesChanged or FilesMissing
	// still need InstalledMod.Reinstall, which needs the network.
	Status *Status
}

// Repair finishes or undoes an interrupted change. It works offline and does
// not touch files that a player changed or deleted.
//
// Kinds: GameRunning, NotGameFolder, Busy, Failed.
func (c *Client) Repair(ctx context.Context, root string) (*RepairResult, error) {
	root, err := gameRoot(root)
	if err != nil {
		return nil, err
	}
	if !c.changing.TryLock() {
		return nil, &Error{Kind: KindBusy}
	}
	defer c.changing.Unlock()
	before, err := c.Status(ctx, root)
	if err != nil {
		return nil, err
	}
	if before.Busy {
		return nil, &Error{Kind: KindBusy}
	}
	if before.Interrupted != nil {
		if before.GameRunning {
			return nil, blocked("", []Blocker{{Kind: KindGameRunning}})
		}
		if err := c.ensureProfile(); err != nil {
			return nil, localError(err)
		}
		err := c.service(root).Recover(context.WithoutCancel(ctx), c.profile())
		// The folder may belong to another installation; the recovery is done.
		if err != nil && !errors.Is(err, commands.ErrOtherProfile) {
			return nil, localError(err)
		}
	}
	after, err := c.Status(context.WithoutCancel(ctx), root)
	if err != nil {
		return nil, err
	}
	return &RepairResult{before.Interrupted, after}, nil
}

// RemoveResult says what a removal did.
type RemoveResult struct {
	// Removed are the mod and dependencies that nothing else needs.
	Removed []string
	// LoaderRemoved means that UE4SS went with the last mod that used it.
	LoaderRemoved bool
	// KeptFiles were changed by the player and stay in the game folder.
	KeptFiles []string
}

// Remove deletes a mod from the game folder and its record. It works offline.
// The mod's data in mtmod/data stays.
//
// Kinds: GameRunning, Interrupted, NotInstalled, ModConflict if another mod
// needs it, ManagedElsewhere, NotGameFolder, Busy, Failed.
func (c *Client) Remove(ctx context.Context, root, id string) (*RemoveResult, error) {
	root, err := gameRoot(root)
	if err != nil {
		return nil, err
	}
	if !c.changing.TryLock() {
		return nil, &Error{Kind: KindBusy}
	}
	defer c.changing.Unlock()
	status, err := c.Status(ctx, root)
	if err != nil {
		return nil, err
	}
	if status.Busy {
		return nil, &Error{Kind: KindBusy}
	}
	if err := blocked("", status.folderBlockers()); err != nil {
		return nil, err
	}
	if err := checkGame(root); err != nil {
		return nil, err
	}
	if err := c.ensureProfile(); err != nil {
		return nil, localError(err)
	}
	change := commands.DirectChange{Remove: id, Label: id, Check: func() error { return c.unchanged(root, status.GameSHA256, status.index.IndexSHA256) }}
	result, err := c.service(root).ApplyDirect(context.WithoutCancel(ctx), c.profile(), change)
	if err != nil {
		return nil, c.installError(root, err)
	}
	return &RemoveResult{result.Removed, result.RuntimeRemoved, result.Kept}, nil
}
