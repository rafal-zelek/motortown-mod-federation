// Package client installs, updates, repairs and removes Motor Town mods in the
// game client. It is made for launchers: every result and refusal is data.
//
// A mod is trusted only through the GitHub attestation of its release, and
// nothing in this package can skip that check. See docs/client-api.md.
package client

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/runtimevendor"
)

// UE4SSVersion is the only UE4SS release that is installed, and UE4SSURL and
// UE4SSSHA256 are its archive.
const (
	UE4SSVersion = runtimevendor.Version
	UE4SSURL     = runtimevendor.SourceURL
	UE4SSSHA256  = runtimevendor.ArchiveSHA256
)

type Options struct {
	// Dir keeps the records of one game folder and the caches. It must be
	// outside the game folder.
	Dir string
	// HTTPClient supplies the transport, such as a proxy. Its redirect policy
	// and cookies are not used. Nil means http.DefaultTransport.
	HTTPClient *http.Client
	// UE4SSArchive is a local copy of UE4SSURL to use instead of downloading
	// it. New refuses any other file.
	UE4SSArchive string
	// Reserved maps mod IDs to the only repository that may provide each, also as
	// a dependency of another mod. Reserve the IDs of the launcher's own mods.
	Reserved map[string]Reservation
}

// Reservation is the one repository of a mod.
type Reservation struct {
	// Repository is "owner/name". It is required.
	Repository string
	// RepositoryID is its number on GitHub, which alone decides if it is set: a
	// name can be given up and registered by somebody else.
	// gh api repos/OWNER/NAME --jq .id
	RepositoryID string
}

func (r Reservation) allows(repository, id string) bool {
	if r.RepositoryID != "" {
		return r.RepositoryID == id
	}
	return strings.EqualFold(r.Repository, repository)
}

// Client is safe for concurrent use. Only one change runs at a time; another
// one fails with KindBusy.
type Client struct {
	dir, archive string
	reserved     map[string]Reservation
	fetch        fetcher
	catalogs     *cache
	images       *cache
	releases     *cache

	changing sync.Mutex
	trust    trust
	exe      exeCache

	// Replaced by tests.
	running      func() (bool, error)
	runtimeFiles func(ctx context.Context, target, root, archive string) (map[string][]byte, error)
	loaderReady  func(root string) bool
	maxChange    int64
}

// New creates Options.Dir if needed. It uses no network.
func New(options Options) (*Client, error) {
	if options.Dir == "" {
		return nil, errors.New("client: Options.Dir is empty")
	}
	for id, reservation := range options.Reserved {
		repository, err := ParseRepository(reservation.Repository)
		if err == nil {
			err = manifest.ValidatePackageID(id)
		}
		if err != nil || repository != reservation.Repository {
			return nil, fmt.Errorf("client: Options.Reserved[%q] names no mod and owner/name: %w", id, err)
		}
	}
	dir, err := filepath.Abs(options.Dir)
	if err == nil {
		err = os.MkdirAll(dir, 0700)
	}
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		return nil, fmt.Errorf("client: %w", err)
	}
	archive := options.UE4SSArchive
	if archive != "" {
		if archive, err = filepath.Abs(archive); err == nil {
			err = runtimevendor.CheckArchive(archive)
		}
		if err != nil {
			return nil, fmt.Errorf("client: %w", err)
		}
	}
	program, err := gameexe.For(manifest.Client)
	if err != nil {
		return nil, err
	}
	caches := filepath.Join(dir, "cache")
	c := &Client{
		dir: dir, archive: archive, reserved: maps.Clone(options.Reserved), fetch: newFetcher(options.HTTPClient),
		catalogs:  &cache{dir: filepath.Join(caches, "catalogs"), limit: 16 << 20},
		images:    &cache{dir: filepath.Join(caches, "files"), limit: 128 << 20},
		releases:  &cache{dir: filepath.Join(caches, "releases"), limit: 512 << 20},
		maxChange: maxChange,
		running:   program.Running, runtimeFiles: runtimevendor.Files,
		loaderReady: func(root string) bool { return runtimevendor.Installed(manifest.Client, root) },
	}
	c.trust.verifier = attest.NewVerifier(attest.Roots{})
	c.trust.dir = filepath.Join(dir, "sigstore")
	return c, nil
}

// trust guards the verifier and keeps a refreshed Sigstore root for a day.
type trust struct {
	sync.Mutex
	verifier *attest.Verifier
	dir      string
	opened   time.Time
}

func (t *trust) use() *attest.Verifier {
	if time.Since(t.opened) > 24*time.Hour {
		t.verifier.Use(t.dir, false, false)
		t.opened = time.Now()
	}
	return t.verifier
}

// exeCache avoids hashing the game program for every Status.
type exeCache struct {
	sync.Mutex
	name     string
	size     int64
	modified time.Time
	sha256   string
}

func (e *exeCache) hash(root string) (string, error) {
	program, err := gameexe.For(manifest.Client)
	if err != nil {
		return "", err
	}
	name := filepath.Join(root, filepath.FromSlash(program.Path))
	info, err := os.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	e.Lock()
	defer e.Unlock()
	if e.name == name && e.size == info.Size() && e.modified.Equal(info.ModTime()) {
		return e.sha256, nil
	}
	digest, err := program.SHA256(root)
	if err == nil {
		e.name, e.size, e.modified, e.sha256 = name, info.Size(), info.ModTime(), digest
	}
	return digest, err
}

func (c *Client) profile() string { return filepath.Join(c.dir, "motortown.toml") }

// service works on the game folder root, whatever folder was used before.
func (c *Client) service(root string) commands.Service {
	return commands.Service{Root: root, RuntimeFiles: c.runtimeFiles}
}

// ensureProfile writes an empty profile on first use.
func (c *Client) ensureProfile() error {
	if _, err := os.Stat(c.profile()); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return commands.Init(c.profile(), manifest.Client)
}

// gameRoot resolves the folder that contains MotorTown.
func gameRoot(root string) (string, error) {
	if root == "" {
		return "", &Error{Kind: KindNotGameFolder, Err: errors.New("no game folder")}
	}
	resolved, err := filepath.Abs(root)
	if err == nil {
		resolved, err = filepath.EvalSymlinks(resolved)
	}
	if err != nil {
		return "", &Error{Kind: KindNotGameFolder, Files: []string{root}, Err: err}
	}
	return resolved, nil
}

func checkGame(root string) error {
	program, err := gameexe.For(manifest.Client)
	if err != nil {
		return err
	}
	if err := program.CheckRoot(root); err != nil {
		return &Error{Kind: KindNotGameFolder, Files: []string{root}, Err: err}
	}
	return nil
}

var (
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	namePattern  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
)

// ParseRepository turns what a player pasted into "owner/name". It accepts a
// link to any page of the repository, with or without https:// and .git.
func ParseRepository(link string) (string, error) {
	invalid := &Error{Kind: KindInvalidLink, Err: fmt.Errorf("%q is not a GitHub repository", link)}
	rest := strings.TrimSpace(link)
	if scheme, after, ok := strings.Cut(rest, "://"); ok {
		if !strings.EqualFold(scheme, "https") && !strings.EqualFold(scheme, "http") {
			return "", invalid
		}
		rest = after
	}
	hadHost := false
	for _, host := range []string{"www.github.com/", "github.com/"} {
		if len(rest) >= len(host) && strings.EqualFold(rest[:len(host)], host) {
			rest, hadHost = rest[len(host):], true
			break
		}
	}
	if !hadHost && (strings.Contains(link, "://") || strings.Count(rest, "/") != 1) {
		return "", invalid
	}
	rest, _, _ = strings.Cut(rest, "?")
	rest, _, _ = strings.Cut(rest, "#")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return "", invalid
	}
	owner, name := parts[0], strings.TrimSuffix(parts[1], ".git")
	if !ownerPattern.MatchString(owner) || !namePattern.MatchString(name) || name == "." || name == ".." {
		return "", invalid
	}
	return owner + "/" + name, nil
}

// busy maps the errors of the installation lock.
func isBusy(err error) bool { return errors.Is(err, install.ErrBusy) }
