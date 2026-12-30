// Package modsui is a mod manager for Motor Town that any program can show: the
// web page of the Mods screens and the HTTP API behind it, on top of package
// client. Nothing is installed unless the player asks.
//
// A program with its own loopback server mounts Service.Handler. Serve does the
// rest for one without. See docs/client-api.md.
package modsui

import (
	"cmp"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/client"
)

// The page, built from web/mods. It is committed, because the go command cannot
// build it for a program that imports this package.
//
//go:embed dist
var dist embed.FS

var page = func() fs.FS {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return files
}()

type Options struct {
	// Dir keeps the player's choices and the records of one game folder. It must
	// be outside the game folder.
	Dir string
	// Token has to come with every API request, in TokenHeader. The page takes it
	// from the fragment of its address: <page>#<token>.
	Token string

	// App is what the page calls the program, "Mod Federation" by default.
	App string
	// HomeURL is where Back leads from the list of mods, such as "/". It is a path
	// on the same server and gets the token as its fragment. Without it there is
	// no Back.
	HomeURL string
	// Language is "en" or "pl". By default the browser decides.
	Language string
	// Theme sets CSS variables of web/mods/src/theme.css, which has the default
	// look, such as "--mods-accent": "#6140d5".
	Theme map[string]string

	// Repositories are on the list of a new installation. The player can remove
	// them and bring them back.
	Repositories []Repository

	// FindGame returns the folder that contains MotorTown. Its error is shown to
	// the player. By default it is the game in the local Steam libraries.
	FindGame func() (string, error)
	// OpenURL opens a page in the browser, OpenFolder a folder of the game. By
	// default the system does.
	OpenURL, OpenFolder func(string) error
	// Transport reaches GitHub. Nil means http.DefaultTransport.
	Transport http.RoundTripper
}

type Repository struct {
	// Repo is "owner/name".
	Repo string
	// Name is shown until the first download of the catalog.
	Name string
	// ID is the repository's number on GitHub, which nobody can take over with its
	// name: gh api repos/OWNER/NAME --jq .id
	ID string
	// Reserved are IDs of mods that no other repository can provide, neither in
	// its catalog nor as a dependency of a mod. Set ID too.
	Reserved []string
}

var themeName = regexp.MustCompile(`^--mods-[a-z-]+$`)

// complete checks the options and fills in the defaults.
func (o *Options) complete() error {
	if o.Token == "" {
		return errors.New("modsui: Options.Token is empty")
	}
	if home, err := url.Parse(o.HomeURL); err != nil || o.HomeURL != "" && (!strings.HasPrefix(o.HomeURL, "/") || home.Host != "" || home.Fragment != "") {
		return fmt.Errorf("modsui: Options.HomeURL %q is not a path", o.HomeURL)
	}
	if !slices.Contains([]string{"", "en", "pl"}, o.Language) {
		return fmt.Errorf("modsui: Options.Language %q is not supported", o.Language)
	}
	for name := range o.Theme {
		// An unknown name would have no effect.
		if css, err := fs.ReadFile(page, "app.css"); err != nil || !themeName.MatchString(name) || !strings.Contains(string(css), name+":") {
			return fmt.Errorf("modsui: Options.Theme has no variable %q", name)
		}
	}
	o.Repositories = slices.Clone(o.Repositories)
	for i := range o.Repositories {
		repo, err := client.ParseRepository(o.Repositories[i].Repo)
		if err != nil {
			return fmt.Errorf("modsui: %w", err)
		}
		repo = strings.ToLower(repo)
		o.Repositories[i].Repo, o.Repositories[i].Name = repo, cmp.Or(o.Repositories[i].Name, repo)
	}
	o.App = cmp.Or(o.App, "Mod Federation")
	if o.FindGame == nil {
		o.FindGame = func() (string, error) { return FindGame(SteamFolders()) }
	}
	if o.OpenURL == nil {
		o.OpenURL = OpenURL
	}
	if o.OpenFolder == nil {
		o.OpenFolder = openFolder
	}
	return nil
}

// reservations tells Federation who may provide the reserved mods.
func (o *Options) reservations() map[string]client.Reservation {
	result := map[string]client.Reservation{}
	for _, repo := range o.Repositories {
		for _, id := range repo.Reserved {
			if _, taken := result[id]; !taken {
				result[id] = client.Reservation{Repository: repo.Repo, RepositoryID: repo.ID}
			}
		}
	}
	return result
}

// repositoryID is the number that the program knows for a repository, or empty.
func (o *Options) repositoryID(repo string) string {
	for _, known := range o.Repositories {
		if known.Repo == repo {
			return known.ID
		}
	}
	return ""
}

// reservedBy returns the only repository that can offer a mod, if there is one.
func (o *Options) reservedBy(id string) string {
	for _, repo := range o.Repositories {
		if slices.Contains(repo.Reserved, id) {
			return repo.Repo
		}
	}
	return ""
}
