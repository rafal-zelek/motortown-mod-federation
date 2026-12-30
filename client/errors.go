package client

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
)

// Kind says what is wrong. Texts of errors are for logs only.
type Kind string

const (
	// Catalogs.

	// KindInvalidLink: not a link to a GitHub repository.
	KindInvalidLink Kind = "invalid-link"
	// KindNotFound: there is no such repository, it is private, or it has no
	// such file. GitHub answers the same for all three.
	KindNotFound Kind = "not-found"
	// KindInvalid: the catalog or one of its files breaks the rules, or a mod
	// wants to write Files that are not its own.
	KindInvalid Kind = "invalid"
	// KindTooNew: the catalog has a later format.
	KindTooNew Kind = "too-new"
	// KindServerOnly: the catalog lists only mods for dedicated servers.
	KindServerOnly Kind = "server-only"

	// The network.

	// KindOffline: Error.Host could not be reached or did not serve us.
	KindOffline Kind = "offline"
	// KindDownloadFailed: the release is not there (HTTPStatus 404), or the
	// download broke off.
	KindDownloadFailed Kind = "download-failed"
	// KindTooLarge: a release is over the limit for one release, or a mod with its
	// dependencies is over the limit for one change.
	KindTooLarge Kind = "too-large"

	// Blockers that the player can accept through Decisions.

	KindUnknownBuild Kind = "unknown-build"
	KindFlagged      Kind = "flagged"
	KindUnscanned    Kind = "unscanned"

	// KindMorePackages: other mods come with this one. Packages is the full list,
	// which the player has not seen yet. Show it, call Plan.Confirm and then Apply
	// again.
	KindMorePackages Kind = "more-packages"

	// Blockers of the release. Nothing can waive them.

	KindAttestationMissing Kind = "attestation-missing"
	KindAttestationInvalid Kind = "attestation-invalid"
	// KindCatalogMismatch: the release is genuine, but does not hold the mod and
	// version that were asked for.
	KindCatalogMismatch Kind = "catalog-mismatch"
	// KindReleaseReplaced: the installed version now has other bytes.
	KindReleaseReplaced Kind = "release-replaced"
	// KindRepositoryChanged: another repository has the name, or offers the mod,
	// of the one that was trusted first.
	KindRepositoryChanged Kind = "repository-changed"
	// KindReserved: only another repository may provide this mod; see
	// Options.Reserved. Packages is what was refused.
	KindReserved Kind = "reserved-mod"
	// KindIncompatible: the mod does not run on this game or loader at all.
	KindIncompatible Kind = "incompatible"

	// Blockers of the game folder.

	KindGameRunning   Kind = "game-running"
	KindForeignLoader Kind = "foreign-loader"
	// KindInterrupted: call Repair first.
	KindInterrupted Kind = "interrupted"
	// KindChangedFiles: the player changed Files, so they are not overwritten.
	KindChangedFiles Kind = "changed-files"
	// KindModConflict: Mods own or need the same thing in different versions.
	KindModConflict Kind = "mod-conflict"
	// KindManagedElsewhere: another settings file manages the game folder.
	KindManagedElsewhere Kind = "managed-elsewhere"
	KindNotGameFolder    Kind = "not-game-folder"

	// Everything else.

	KindNotInstalled Kind = "not-installed"
	// KindDowngrade: the installed version is newer.
	KindDowngrade Kind = "downgrade"
	// KindStateChanged: the game or the mods changed since Plan. Plan again.
	KindStateChanged Kind = "state-changed"
	// KindBusy: another change is running, maybe in another program.
	KindBusy     Kind = "busy"
	KindCanceled Kind = "canceled"
	// KindFailed: reading or writing local files failed; see Files.
	KindFailed Kind = "failed"
)

// Step is a part of Apply.
type Step string

const (
	StepCheck    Step = "check"
	StepDownload Step = "download"
	StepVerify   Step = "verify"
	StepInstall  Step = "install"
)

// Error is the only error type of this package, except for wrong Options.
type Error struct {
	Kind Kind
	// Step is set by Apply.
	Step Step
	// Blockers has all that stops the change. Kind is that of the first.
	Blockers []Blocker
	// Files are relative to the game folder with /, or absolute outside of it.
	Files []string
	// Host and HTTPStatus describe a failed download.
	Host       string
	HTTPStatus int
	Err        error
}

func (e *Error) Error() string {
	text := string(e.Kind)
	if e.Host != "" {
		text += " (" + e.Host + ")"
	}
	if len(e.Files) > 0 {
		text += ": " + strings.Join(e.Files, ", ")
	}
	if e.Err != nil {
		text += ": " + e.Err.Error()
	}
	return text
}

func (e *Error) Unwrap() error { return e.Err }

// KindOf returns the kind of an error from this package, and is empty for nil.
func KindOf(err error) Kind {
	if err == nil {
		return ""
	}
	var typed *Error
	if errors.As(err, &typed) {
		return typed.Kind
	}
	return KindFailed
}

// Blocker is one reason why a change cannot be made. Which fields are set
// depends on the Kind.
type Blocker struct {
	Kind Kind `json:"kind"`
	// Files are relative to the game folder.
	Files []string `json:"files,omitempty"`
	// Mod and Version are what it is about, maybe a dependency.
	Mod     string `json:"mod,omitempty"`
	Version string `json:"version,omitempty"`
	// SHA256 is the file that a decision is about.
	SHA256 string `json:"sha256,omitempty"`
	Scan   *Scan  `json:"scan,omitempty"`
	// GameSHA256 is the game program that nobody tested the mod with.
	GameSHA256   string   `json:"gameSha256,omitempty"`
	TestedBuilds []string `json:"testedBuilds,omitempty"`
	// Mods are the others involved in KindModConflict.
	Mods []string `json:"mods,omitempty"`
	// Owner is the settings file of KindManagedElsewhere.
	Owner string `json:"owner,omitempty"`
	// Packages are those of KindMorePackages and KindReserved.
	Packages []PlannedPackage `json:"packages,omitempty"`
}

// Waivable reports whether the player may accept it through Decisions.
func (b Blocker) Waivable() bool {
	return b.Kind == KindFlagged || b.Kind == KindUnscanned || b.Kind == KindUnknownBuild
}

// Decisions are what the player accepted. Each entry holds for one file, and
// UnknownBuild also for one build of the game. There is deliberately none for a
// missing attestation or a release that is not what the catalog says.
type Decisions struct {
	Flagged      []FlaggedDecision `json:"flagged,omitempty"`
	Unscanned    []string          `json:"unscanned,omitempty"` // SHA-256 of the file
	UnknownBuild []BuildDecision   `json:"unknownBuild,omitempty"`
}

// FlaggedDecision accepts the scan result with this fingerprint. New findings
// for the same file change the fingerprint.
type FlaggedDecision struct {
	SHA256      string `json:"sha256"`
	Fingerprint string `json:"fingerprint"`
}

// BuildDecision accepts one file of a mod on one build of the game that nobody
// tested it with.
type BuildDecision struct {
	Mod        string `json:"mod"`
	Version    string `json:"version"`
	SHA256     string `json:"sha256"`
	GameSHA256 string `json:"gameSha256"`
}

// Accept records that the player accepted the blocker. It returns false, and
// records nothing, for one that cannot be accepted.
func (d *Decisions) Accept(b Blocker) bool {
	switch {
	case b.Kind == KindFlagged && b.Scan != nil:
		d.Flagged = append(d.Flagged, FlaggedDecision{b.SHA256, b.Scan.Fingerprint})
	case b.Kind == KindUnscanned && b.SHA256 != "":
		d.Unscanned = append(d.Unscanned, b.SHA256)
	case b.Kind == KindUnknownBuild && b.SHA256 != "" && b.GameSHA256 != "":
		d.UnknownBuild = append(d.UnknownBuild, BuildDecision{b.Mod, b.Version, b.SHA256, b.GameSHA256})
	default:
		return false
	}
	return true
}

func (d Decisions) flagged(sha string, fingerprints []string) bool {
	want := security.Combined(fingerprints)
	for _, decision := range d.Flagged {
		if decision.SHA256 == sha && decision.Fingerprint == want {
			return true
		}
	}
	return false
}

func blocked(step Step, blockers []Blocker) error {
	if len(blockers) == 0 {
		return nil
	}
	return &Error{Kind: blockers[0].Kind, Step: step, Blockers: blockers, Files: blockers[0].Files}
}

func canceled(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return &Error{Kind: KindCanceled, Err: context.Cause(ctx)}
}

// at sets the step of an error that has none.
func at(step Step, err error) error {
	var typed *Error
	if !errors.As(err, &typed) {
		return err
	}
	if typed.Step == "" {
		typed.Step = step
	}
	return err
}

// localError classifies what the installer refuses.
func localError(err error) error {
	if err == nil {
		return nil
	}
	var (
		typed        *Error
		modified     *install.ModifiedError
		loader       *commands.ConflictError
		program      *commands.ProgramError
		dependency   *commands.DependencyError
		conflict     *ownership.ConflictError
		incompatible *commands.IncompatibleError
		repository   *commands.RepositoryError
		territory    *ownership.TerritoryError
		file         *fs.PathError
	)
	refuse := func(b Blocker) error {
		return &Error{Kind: b.Kind, Blockers: []Blocker{b}, Files: b.Files, Err: err}
	}
	switch {
	case errors.As(err, &typed):
		return err
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return &Error{Kind: KindCanceled, Err: err}
	case isBusy(err):
		return &Error{Kind: KindBusy, Err: err}
	case errors.Is(err, commands.ErrNotInstalled):
		return &Error{Kind: KindNotInstalled, Err: err}
	case errors.Is(err, commands.ErrOtherProfile):
		return refuse(Blocker{Kind: KindManagedElsewhere})
	case errors.As(err, &modified):
		return refuse(Blocker{Kind: KindChangedFiles, Files: []string{modified.Path}})
	case errors.As(err, &loader):
		return refuse(Blocker{Kind: KindForeignLoader, Files: loader.Files})
	case errors.As(err, &dependency):
		return refuse(Blocker{Kind: KindModConflict, Mod: dependency.Needs, Version: dependency.Version, Mods: []string{dependency.Package}})
	case errors.As(err, &conflict):
		return refuse(Blocker{Kind: KindModConflict, Files: []string{conflict.Path}, Mods: conflict.Packages})
	case errors.As(err, &territory):
		return refuse(Blocker{Kind: KindInvalid, Mod: territory.Package, Files: []string{territory.Path}})
	case errors.As(err, &repository):
		return refuse(Blocker{Kind: KindRepositoryChanged, Mod: repository.Mod})
	case errors.As(err, &incompatible), errors.As(err, &program):
		return refuse(Blocker{Kind: KindIncompatible})
	case errors.As(err, &file):
		return &Error{Kind: KindFailed, Files: []string{file.Path}, Err: err}
	}
	return &Error{Kind: KindFailed, Err: fmt.Errorf("local change: %w", err)}
}
