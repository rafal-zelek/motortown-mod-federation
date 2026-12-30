package commands

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/termtext"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

type ReleaseSource interface {
	Resolve(context.Context, resolver.SourceSelector, manifest.Target) (*github.Resolved, error)
	ResolveTag(context.Context, resolver.SourceSelector, string) (*github.Resolved, error)
	ResolveLocked(context.Context, resolver.SourceSelector, manifest.LockedPackage) (*github.Resolved, error)
}

type Service struct {
	// RuntimeFiles gets the target, the game root and a local UE4SS archive.
	RuntimeFiles func(context.Context, string, string, string) (map[string][]byte, error)
	Source       ReleaseSource
	// Trust is what Source verifies attestations with. The service tells it
	// where this installation keeps its Sigstore trusted root.
	Trust    *attest.Verifier
	VT       *vt.Client
	VTKey    credentials.Secret
	LockPath string
	// Root replaces the game folder that the profile names. A folder whose old
	// profile is gone then passes to this one.
	Root   string
	Strict bool
	Output io.Writer
	// Allow accepts scan results: finding fingerprints, or NoScan. What it
	// accepts is recorded in the profile for the exact package.
	Allow []string
}

type profile struct {
	projectPath, lockPath, ownershipPath string
	project                              manifest.Project
	desiredBytes, lockBytes              []byte
	lock                                 manifest.Lock
	oldLock                              error
	target                               install.Target
	// adopts is explained at Service.Root.
	adopts bool
	// dev keeps the packed working copies, so that one command packs each once
	// and uses the same files throughout.
	dev map[string][]release.DevPackage
}

func (s Service) paths(path string) (string, string, error) {
	file, err := filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	lock := s.LockPath
	if lock == "" {
		lock = strings.TrimSuffix(file, filepath.Ext(file)) + ".lock"
	}
	lock, err = filepath.Abs(lock)
	if err == nil && file == lock {
		err = errors.New("desired file and lockfile must be different paths")
	}
	return file, lock, err
}

func (s Service) readProfile(path string, readLock bool) (profile, error) {
	p := profile{adopts: s.Root != ""}
	var err error
	p.projectPath, p.lockPath, err = s.paths(path)
	if err != nil {
		return p, err
	}
	p.desiredBytes, err = os.ReadFile(p.projectPath)
	if err != nil {
		return p, err
	}
	p.project, err = manifest.ParseProject(p.desiredBytes)
	if err != nil {
		return p, err
	}
	root := p.project.Target.Root
	if !filepath.IsAbs(root) {
		root = filepath.Join(filepath.Dir(p.projectPath), root)
	}
	if s.Root != "" {
		root = s.Root
	}
	p.target = p.project.Target
	p.target.Root = root
	p.ownershipPath = filepath.Join(root, ".mtpm", "ownership.json")
	if p.ownershipPath == p.projectPath || p.ownershipPath == p.lockPath {
		return p, errors.New("profile path overlaps ownership metadata")
	}
	if readLock {
		err = s.readLock(&p)
	}
	// A launcher installs only attested releases, whatever its files say.
	if err == nil && p.adopts {
		err = p.refuseDev("this installation takes only attested releases")
	}
	return p, err
}

func (s Service) readLock(p *profile) error {
	data, err := os.ReadFile(p.lockPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	lock, err := lockfile.Decode(data)
	if errors.Is(err, manifest.ErrOldLock) {
		// A new lock replaces it; only --locked needs its content.
		p.lockBytes, p.oldLock = data, fmt.Errorf("%s: %w", filepath.Base(p.lockPath), err)
		return nil
	}
	if err != nil {
		return err
	}
	if lock.Project != p.project.Project.Name {
		return fmt.Errorf("lock belongs to project %q", lock.Project)
	}
	p.lock, p.lockBytes = lock, data
	return nil
}

// useRoot points the verifier at the trusted root of this installation. A
// command that installs keeps the root it refreshed; --locked never asks the
// network for one.
func (s Service) useRoot(p *profile, installs, locked bool) {
	if s.Trust != nil {
		s.Trust.Use(filepath.Join(filepath.Dir(p.ownershipPath), "sigstore"), !installs, locked)
	}
}

func (s Service) printf(format string, args ...any) {
	if s.Output != nil {
		// Arguments carry publisher-controlled text, which must not drive the terminal
		// or forge extra lines.
		line, newline := strings.CutSuffix(fmt.Sprintf(format, args...), "\n")
		if line = termtext.Line(line); newline {
			line += "\n"
		}
		io.WriteString(s.Output, line)
	}
}

func hash(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func selector(repo, id, packagePath, version string) resolver.SourceSelector {
	return resolver.SourceSelector{
		RepositoryURL: "https://github.com/" + repo, PackageID: id, PackagePath: packagePath, Selector: version,
	}
}

// Init writes a profile for target, or for the program found beside it when
// target is empty.
func Init(path, target string) error {
	if target == "" {
		root, err := filepath.Abs(filepath.Dir(path))
		if err != nil {
			return err
		}
		if target, err = gameexe.Detect(root); err != nil {
			return err
		}
	} else if _, err := gameexe.For(target); err != nil {
		return err
	}
	project := manifest.Project{
		Schema:  "motortown/v1",
		Project: manifest.ProjectInfo{Name: "motortown"},
		Target:  manifest.Target{Type: target, Game: "MotorTown", Root: "."},
		Install: manifest.InstallPolicy{RestartPolicy: "report"},
	}
	data, err := toml.Marshal(project)
	if err != nil {
		return err
	}
	if _, err := manifest.ParseProject(data); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
