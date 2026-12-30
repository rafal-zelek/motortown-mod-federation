package client

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

const (
	evil      = "evil/skin"
	evilSkin  = "evil.skin"
	companion = "rafal.companion"
)

// from attests for a repository with this GitHub ID.
func from(id string) func(*attesttest.Claims) {
	return func(c *attesttest.Claims) { c.RepositoryID = id }
}

// publishAs is publish for a repository with this GitHub ID.
func (w *world) publishAs(id, repository, tag string, packs ...pack) {
	w.t.Helper()
	w.github.set(releaseURL(repository, tag), zipped(w.t, w.release(repository, tag, packs, from(id))))
}

func (w *world) reserve(reserved map[string]Reservation) {
	c, err := New(Options{Dir: w.dir, Reserved: reserved})
	must(w.t, err)
	w.Client.reserved = c.reserved
}

func needing(id, version string, needs, sources map[string]string) pack {
	p := mod(id, version)
	p.needs, p.sources = needs, sources
	return p
}

// A mod brings a dependency with the ID of the launcher's own mod.
func TestDependencyCannotTakeAReservedID(t *testing.T) {
	skin := change(evilSkin, "1.0.0")
	skin.Repository = evil
	genuine := change(companion, "1.0.0")
	genuine.Repository = "rafal/companion"
	for name, reservation := range map[string]Reservation{
		"by name": {Repository: "rafal/companion"},
		"by ID":   {Repository: "rafal/old-name", RepositoryID: "7"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.reserve(map[string]Reservation{companion: reservation})
			w.publishAs("666", evil, "v1.0.0", needing(evilSkin, "1.0.0", map[string]string{companion: "9.9.9"}, nil), mod(companion, "9.9.9"))
			w.publishAs("7", "rafal/companion", "v1.0.0", mod(companion, "1.0.0"))
			before := w.snapshot()
			_, err := w.apply(skin, Decisions{})
			failure := wantKind(t, err, KindReserved)
			if b := failure.Blockers[0]; failure.Step != StepVerify || b.Mod != companion || b.Waivable() || (&Decisions{}).Accept(b) || len(b.Packages) != 1 || b.Packages[0].Repository != evil {
				t.Fatalf("%+v", failure)
			}
			if !maps.Equal(before, w.snapshot()) {
				t.Fatal("changed the game folder")
			}
			// Nor can another repository offer it itself.
			direct := change(companion, "9.9.9")
			direct.Repository, direct.Tag = evil, "v1.0.0"
			_, err = w.apply(direct, Decisions{})
			wantKind(t, err, KindReserved)
			_, err = w.apply(genuine, Decisions{})
			must(t, err)
		})
	}
	if _, err := New(Options{Dir: t.TempDir(), Reserved: map[string]Reservation{companion: {}}}); err == nil {
		t.Fatal("a reservation for nobody")
	}
}

// The player sees what else comes with a mod before it is installed.
func TestDependenciesAreShownFirst(t *testing.T) {
	w := newWorld(t)
	needs, sources := map[string]string{"other.lib": "1.0.0"}, map[string]string{"other.lib": "github:other/lib"}
	w.publish(repo, "v1.0.0", needing(modID, "1.0.0", needs, sources))
	w.publishAs("8", "other/lib", "v1.0.0", mod("other.lib", "1.0.0"))
	plan := w.planFor(change(modID, "1.0.0"))
	if len(plan.Packages) != 1 || plan.Packages[0].ID != modID || plan.Packages[0].Repository != repo {
		t.Fatalf("%+v", plan.Packages)
	}
	before := w.snapshot()
	_, err := w.Apply(t.Context(), plan, Decisions{}, nil)
	failure := wantKind(t, err, KindMorePackages)
	blocker := failure.Blockers[0]
	if len(blocker.Packages) != 2 || blocker.Waivable() || (&Decisions{}).Accept(blocker) || !maps.Equal(before, w.snapshot()) {
		t.Fatalf("%+v", failure)
	}
	lib, main := blocker.Packages[0], blocker.Packages[1]
	if lib.ID != "other.lib" || lib.Version != "1.0.0" || lib.Repository != "other/lib" || lib.RepositoryID != "8" || len(lib.SHA256) != 64 ||
		main.ID != modID || main.Repository != repo || len(main.SHA256) != 64 {
		t.Fatalf("%+v", blocker.Packages)
	}
	// The list is for exactly these files.
	if plan.Confirm(Blocker{Kind: KindFlagged}) || !plan.Confirm(blocker) {
		t.Fatal("Confirm")
	}
	changed := mod("other.lib", "1.0.0")
	changed.files["Scripts/main.lua"] = "print('other bytes')"
	w.publishAs("8", "other/lib", "v1.0.0", changed)
	_, err = w.Apply(t.Context(), plan, Decisions{}, nil)
	failure = wantKind(t, err, KindMorePackages)
	plan.Confirm(failure.Blockers[0])
	_, err = w.Apply(t.Context(), plan, Decisions{}, nil)
	must(t, err)

	// What is there already needs no second look, also when it is repaired.
	w.publish(repo, "v1.1.0", needing(modID, "1.1.0", needs, sources))
	_, err = w.Apply(t.Context(), w.planFor(change(modID, "1.1.0")), Decisions{}, nil)
	must(t, err)
	must(t, os.RemoveAll(w.path("mtmod/packages/other.lib")))
	_, err = w.Apply(t.Context(), w.planFor(change(modID, "1.1.0")), Decisions{}, nil)
	must(t, err)
	if !w.exists(modFile("other.lib", "Scripts/main.lua")) {
		t.Fatal("not repaired")
	}
}

// A dependency comes from the repository that the verified manifest names, and
// not from another one that has the same ID and version installed.
func TestDependencyFromAnotherRepository(t *testing.T) {
	install := func(t *testing.T) *world {
		w := newWorld(t)
		lib := change("other.lib", "1.0.0")
		lib.Repository = "other/lib"
		w.publishAs("8", "other/lib", "v1.0.0", mod("other.lib", "1.0.0"))
		_, err := w.apply(lib, Decisions{})
		must(t, err)
		return w
	}
	needs := map[string]string{"other.lib": "1.0.0"}
	for name, lose := range map[string]func(*world){
		"installed": func(*world) {},
		"lost record": func(w *world) {
			must(w.t, os.RemoveAll(w.dir))
			w.restart(filepath.Join(w.t.TempDir(), "new"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := install(t)
			lose(w)
			w.publish(repo, "v1.0.0", needing(modID, "1.0.0", needs, nil), mod("other.lib", "1.0.0"))
			before := w.snapshot()
			_, err := w.apply(change(modID, "1.0.0"), Decisions{})
			wantKind(t, err, KindRepositoryChanged)
			if !maps.Equal(before, w.snapshot()) {
				t.Fatal("changed the game folder")
			}
		})
	}
	t.Run("named", func(t *testing.T) {
		w := install(t)
		w.publish(repo, "v1.0.0", needing(modID, "1.0.0", needs, map[string]string{"other.lib": "github:other/lib"}))
		result, err := w.Apply(t.Context(), w.planFor(change(modID, "1.0.0")), Decisions{}, nil)
		must(t, err)
		if len(result.Dependencies) != 0 {
			t.Fatalf("%+v", result)
		}
	})
	t.Run("two repositories for one ID", func(t *testing.T) {
		w := newWorld(t)
		w.publishAs("8", "other/lib", "v1.0.0", mod("other.lib", "1.0.0"))
		w.publish(repo, "v1.0.0",
			needing(modID, "1.0.0", map[string]string{"other.lib": "1.0.0", otherID: "1.0.0"}, nil), mod("other.lib", "1.0.0"),
			needing(otherID, "1.0.0", needs, map[string]string{"other.lib": "github:other/lib"}))
		_, err := w.apply(change(modID, "1.0.0"), Decisions{})
		if failure := wantKind(t, err, KindModConflict); !slices.Contains(failure.Blockers[0].Mods, modID) && !slices.Contains(failure.Blockers[0].Mods, otherID) {
			t.Fatalf("%+v", failure)
		}
	})
}

// The launcher holds a package to the same territory as mtpm does.
func TestPackageCannotWriteIntoAnotherMod(t *testing.T) {
	for _, target := range []string{"mtmod/mods/" + companion, "mtmod/config/" + companion, "mtmod/control", win64 + "ue4ss/Mods/MTModHost"} {
		w := newWorld(t)
		skin := mod(modID, "1.0.0")
		skin.paths = []manifest.ManagedPath{{Source: "payload", Target: target, Strategy: "directory"}}
		w.publish(repo, "v1.0.0", skin)
		_, err := w.apply(change(modID, "1.0.0"), Decisions{})
		failure := wantKind(t, err, KindInvalid)
		if failure.Step != StepVerify || !slices.Equal(failure.Files, []string{target}) || w.exists("mtmod") {
			t.Fatalf("%s: %+v", target, failure)
		}
	}
}

// A small mod can name many large ones. They must not fill the memory before
// anything is verified.
func TestDownloadsOfAChangeAreBounded(t *testing.T) {
	w := newWorld(t)
	needs, sources := map[string]string{}, map[string]string{}
	var each int64
	for _, id := range []string{"other.a", "other.b", "other.c"} {
		repository := strings.Replace(id, ".", "/", 1)
		needs[id], sources[id] = "1.0.0", "github:"+repository
		w.publishAs("8", repository, "v1.0.0", mod(id, "1.0.0"))
		each = int64(len(w.github.files[releaseURL(repository, "v1.0.0")]))
	}
	w.publish(repo, "v1.0.0", needing(modID, "1.0.0", needs, sources))
	first := int64(len(w.github.files[releaseURL(repo, "v1.0.0")]))

	w.maxChange = first + 2*each + each/2
	for _, state := range []string{"download", "cache", "offline"} {
		if state == "offline" {
			// A file that an earlier look at its release has left counts as well.
			_, err := w.ReleaseInfo(t.Context(), "other/c", "v1.0.0", "other.c")
			must(t, err)
			w.github.offline = true
		}
		_, err := w.apply(change(modID, "1.0.0"), Decisions{})
		failure := wantKind(t, err, KindTooLarge)
		if failure.Step != StepDownload || !strings.Contains(failure.Error(), "together") || w.exists("mtmod") {
			t.Fatalf("%s: %v", state, failure)
		}
	}
	w.github.offline = false
	w.maxChange = first + 4*each
	_, err := w.apply(change(modID, "1.0.0"), Decisions{})
	must(t, err)
}

func TestPackageThatGrowsInMemory(t *testing.T) {
	w := newWorld(t)
	p := mod(modID, "1.0.0")
	p.padding = 32 << 20
	w.publish(repo, "v1.0.0", p)
	if size := len(w.github.files[releaseURL(repo, "v1.0.0")]); size > 1<<20 {
		t.Fatal(size)
	}
	_, err := w.apply(change(modID, "1.0.0"), Decisions{})
	if failure := wantKind(t, err, KindTooLarge); failure.Step != StepVerify || !strings.Contains(failure.Error(), "than the release that holds it") {
		t.Fatal(failure)
	}
}
