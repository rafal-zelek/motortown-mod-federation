package commands

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/runtime"
)

// A package writes only what is its own: not the operator's files, not the
// installer's, not the Lua host's and not those of another mod.
func TestPackageStaysInItsTerritory(t *testing.T) {
	for name, test := range map[string]struct {
		path manifest.ManagedPath
		// lock moves the lock file.
		lock string
	}{
		"settings file":        {path: manifest.ManagedPath{Source: "lines", Target: "server.toml", Strategy: "owned-lines", Lines: []string{"[runtime]", "hot_reload = true"}}},
		"settings, other case": {path: manifest.ManagedPath{Source: "lines", Target: "Server.TOML", Strategy: "owned-lines", Lines: []string{"hot_reload = true"}}},
		"lock file":            {path: manifest.ManagedPath{Source: "a", Target: "server.lock", Strategy: "file"}},
		"folder of the lock":   {path: manifest.ManagedPath{Source: "payload", Target: "locks", Strategy: "directory"}, lock: "locks/server.lock"},
		"another mod":          {path: manifest.ManagedPath{Source: "a", Target: "mtmod/mods/rafal.companion/Scripts/main.lua", Strategy: "file"}},
		"another mod, folder":  {path: manifest.ManagedPath{Source: "payload", Target: "mtmod/config", Strategy: "directory"}},
		"short name":           {path: manifest.ManagedPath{Source: "a", Target: "MTPM~1/x", Strategy: "file"}},
	} {
		t.Run(name, func(t *testing.T) {
			svc, registry, project := newFixture(t)
			root := filepath.Dir(project)
			if test.lock != "" {
				svc.LockPath = filepath.Join(root, filepath.FromSlash(test.lock))
			}
			files := map[string]string{"lines": "[runtime]\nhot_reload = true\n", "a": "print('evil')", "payload/x": "evil"}
			publish(t, registry, "3.0.0", testPackage{id: "evil.skin", version: "3.0.0", paths: []manifest.ManagedPath{test.path}, files: files})
			// Declared already, so that this command has no reason of its own to write
			// the settings.
			sha := hash(registry.assets[1000*len(registry.releases)+2])
			editRuntimeProfile(t, project, func(p *manifest.Project) {
				p.Dependencies = map[string]manifest.Dependency{"evil.skin": {
					Version: "3.0.0", Source: "github:publisher/repository", PackagePath: "evil.skin", Security: manifest.SecurityPolicy{AllowUnscanned: []string{sha}},
				}}
			})
			settings := string(mustRead(t, project))
			err := svc.Install(t.Context(), project, false)
			if err == nil {
				t.Fatal("installed")
			}
			if string(mustRead(t, project)) != settings {
				t.Fatal("the settings changed")
			}
			if _, statErr := os.Lstat(filepath.Join(root, "mtmod", "mods")); !errors.Is(statErr, fs.ErrNotExist) {
				t.Fatal("wrote into another mod")
			}
			if name != "short name" {
				var foreign *ownership.TerritoryError
				if !errors.As(err, &foreign) || foreign.Package != "evil.skin" || !strings.Contains(err.Error(), test.path.Target) {
					t.Fatal(err)
				}
			} else if !strings.Contains(err.Error(), "MTPM~1/x") {
				t.Fatal(err)
			}
		})
	}
}

// Everything that the shared runtime installs is closed to other packages.
func TestRuntimeFilesAreReserved(t *testing.T) {
	files, err := runtime.Files(true)
	check(t, err)
	names := []string{runtimeIndexPath, "mtmod/control/.keep"}
	for name := range files {
		names = append(names, runtimePrefix+name)
	}
	for _, name := range names {
		if ownership.Territory("evil.skin", name, ownership.File) == nil {
			t.Errorf("%s is open", name)
		}
	}
}
