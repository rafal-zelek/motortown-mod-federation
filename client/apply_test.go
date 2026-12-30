package client

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe/exetest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
)

func TestInstallUpdateAndRemove(t *testing.T) {
	w := newWorld(t)
	before := w.snapshot()
	w.publish(repo, "v1.0.0", mod(modID, "1.0.0"), mod(otherID, "1.0.0"))
	w.publish(repo, "v1.1.0", mod(modID, "1.1.0"), mod(otherID, "1.1.0"))

	plan := w.planFor(change(modID, "1.0.0"))
	if plan.Action != ActionInstall || plan.From != "" || len(plan.Blockers) != 0 || len(w.github.requests) != 0 {
		t.Fatalf("%+v, requests %v", plan, w.github.requests)
	}
	var steps []Step
	var last Progress
	result, err := w.Apply(t.Context(), plan, Decisions{}, func(p Progress) {
		if len(steps) == 0 || steps[len(steps)-1] != p.Step {
			steps = append(steps, p.Step)
		}
		if p.Step == StepDownload {
			last = p
		}
	})
	must(t, err)
	if !slices.Equal(steps, []Step{StepCheck, StepDownload, StepVerify, StepInstall}) || last.Done == 0 || last.Done != last.Total {
		t.Fatalf("%v %+v", steps, last)
	}
	if !result.LoaderInstalled || result.Repository != repo || result.RepositoryID != attesttest.RepositoryID || result.Release.Version != "1.0.0" {
		t.Fatalf("%+v", result)
	}
	if again := w.install(otherID, "1.0.0"); again.LoaderInstalled {
		t.Fatal("installed the loader twice")
	}
	if got := w.read("mtmod/runtime-index.json"); !strings.Contains(got, `"mods":["author.lights","author.radio"]`) {
		t.Fatal(got)
	}
	// An update leaves the other mod alone and uses only its own release.
	requests := w.github.count(releaseURL(repo, "v1.0.0"))
	plan = w.planFor(change(modID, "1.1.0"))
	if plan.Action != ActionUpdate || plan.From != "1.0.0" {
		t.Fatalf("%+v", plan)
	}
	_, err = w.Apply(t.Context(), plan, Decisions{}, nil)
	must(t, err)
	if w.read(modFile(modID, "Scripts/main.lua")) != "print('1.1.0')" || w.read(modFile(otherID, "Scripts/main.lua")) != "print('1.0.0')" || w.github.count(releaseURL(repo, "v1.0.0")) != requests {
		t.Fatal("wrong files or downloads after the update")
	}
	status := w.status()
	if len(status.Mods) != 2 || status.Mods[0].Version != "1.1.0" || status.Mods[1].Version != "1.0.0" || status.NeedsRepair() || !status.Loader.Installed || len(status.ForeignFiles) != 0 {
		t.Fatalf("%+v", status)
	}
	if status.Mods[0].Repository != repo || status.Mods[0].Tag != "v1.1.0" || status.Mods[0].Scan != ScanClean {
		t.Fatalf("%+v", status.Mods[0])
	}

	w.write("mtmod/data/"+modID+"/save.json", "{}")
	w.github.offline = true
	w.restart(w.dir)
	sent := len(w.github.requests)
	removed, err := w.Remove(t.Context(), w.root, modID)
	must(t, err)
	if removed.LoaderRemoved || !slices.Equal(removed.Removed, []string{modID}) || w.exists("mtmod/packages/"+modID) {
		t.Fatalf("%+v", removed)
	}
	if got := w.read("mtmod/runtime-index.json"); !strings.Contains(got, `"mods":["author.radio"]`) {
		t.Fatal(got)
	}
	if status = w.status(); status.NeedsRepair() || len(status.Mods) != 1 {
		t.Fatalf("%+v", status)
	}
	removed, err = w.Remove(t.Context(), w.root, otherID)
	must(t, err)
	if !removed.LoaderRemoved || len(w.github.requests) != sent {
		t.Fatalf("%+v, requests %v", removed, w.github.requests[sent:])
	}
	before["mtmod/data/"+modID+"/save.json"] = "{}"
	if after := w.snapshot(); !maps.Equal(before, after) {
		t.Fatalf("left behind: %v", slices.Sorted(maps.Keys(after)))
	}
	if w.exists(win64+"ue4ss") || w.exists("mtmod/packages") {
		t.Fatal("left empty folders")
	}
	_, err = w.Remove(t.Context(), w.root, otherID)
	wantKind(t, err, KindNotInstalled)
}

func TestNoBlockerOfTheReleaseCanBeWaived(t *testing.T) {
	for name, test := range map[string]struct {
		kind    Kind
		publish func(*world) []byte
	}{
		"no attestation": {KindAttestationMissing, func(w *world) []byte {
			files := w.release(repo, "v1.0.0", []pack{mod(modID, "1.0.0")})
			delete(files, "release-manifest.sigstore.json")
			return zipped(w.t, files)
		}},
		"changed package": {KindAttestationInvalid, func(w *world) []byte {
			files := w.release(repo, "v1.0.0", []pack{mod(modID, "1.0.0")})
			files["package-0.zip"] = append(files["package-0.zip"], 0)
			return zipped(w.t, files)
		}},
		"changed manifest": {KindAttestationInvalid, func(w *world) []byte {
			files := w.release(repo, "v1.0.0", []pack{mod(modID, "1.0.0")})
			files["release-manifest.json"] = append(files["release-manifest.json"], ' ')
			return zipped(w.t, files)
		}},
		"other repository": {KindAttestationInvalid, func(w *world) []byte {
			return zipped(w.t, w.release("someone/else", "v1.0.0", []pack{mod(modID, "1.0.0")}))
		}},
		"other workflow": {KindAttestationInvalid, func(w *world) []byte {
			return zipped(w.t, w.release(repo, "v1.0.0", []pack{mod(modID, "1.0.0")}, func(c *attesttest.Claims) {
				c.Workflow = "https://github.com/author/mods/.github/workflows/mod-release.yml@refs/tags/v1.0.0"
			}))
		}},
		"not a release": {KindAttestationInvalid, func(*world) []byte { return []byte("<html>") }},
		"other version": {KindCatalogMismatch, func(w *world) []byte {
			return zipped(w.t, w.release(repo, "v1.0.0", []pack{mod(modID, "0.9.0")}))
		}},
		"other tag": {KindCatalogMismatch, func(w *world) []byte {
			return zipped(w.t, w.release(repo, "v0.9.0", []pack{mod(modID, "1.0.0")}))
		}},
		"other mod": {KindCatalogMismatch, func(w *world) []byte {
			return zipped(w.t, w.release(repo, "v1.0.0", []pack{mod(otherID, "1.0.0")}))
		}},
		"server mod": {KindCatalogMismatch, func(w *world) []byte {
			p := mod(modID, "1.0.0")
			p.target = "dedicated"
			return zipped(w.t, w.release(repo, "v1.0.0", []pack{p}))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			before := w.snapshot()
			address := releaseURL(repo, "v1.0.0")
			w.github.set(address, test.publish(w))
			_, err := w.apply(change(modID, "1.0.0"), Decisions{})
			failure := wantKind(t, err, test.kind)
			if failure.Step != StepVerify || len(failure.Blockers) != 1 {
				t.Fatalf("%+v", failure)
			}
			var decisions Decisions
			if failure.Blockers[0].Waivable() || decisions.Accept(failure.Blockers[0]) {
				t.Fatal("can be accepted")
			}
			if _, _, kept := w.releases.load(address); kept {
				t.Fatal("kept the download")
			}
			if !maps.Equal(before, w.snapshot()) || w.exists(".mtpm") {
				t.Fatal("changed the game folder")
			}
			_, err = w.ReleaseInfo(t.Context(), repo, "v1.0.0", modID)
			if name == "other version" {
				must(t, err)
			} else {
				wantKind(t, err, test.kind)
			}
		})
	}
}

func TestScanAndBuildDecisions(t *testing.T) {
	for name, test := range map[string]struct {
		kind   Kind
		change func(*pack)
	}{
		"flagged":       {KindFlagged, func(p *pack) { p.flagged = true }},
		"unscanned":     {KindUnscanned, func(p *pack) { p.unscanned = true }},
		"unknown build": {KindUnknownBuild, func(p *pack) { p.exes = []string{strings.Repeat("b", 64)} }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			for _, version := range []string{"1.0.0", "1.1.0"} {
				p := mod(modID, version)
				test.change(&p)
				w.publish(repo, "v"+version, p)
			}
			plan := w.planFor(change(modID, "1.0.0"))
			_, err := w.Apply(t.Context(), plan, Decisions{}, nil)
			failure := wantKind(t, err, test.kind)
			blocker := failure.Blockers[0]
			if failure.Step != StepVerify || len(failure.Blockers) != 1 || !blocker.Waivable() || blocker.Mod != modID || blocker.Version != "1.0.0" || w.exists("mtmod") {
				t.Fatalf("%+v", failure)
			}
			switch test.kind {
			case KindFlagged:
				if blocker.Scan.State != ScanFlagged || blocker.Scan.Engines != 70 || blocker.Scan.Findings[0].Result != "Trojan.X" || !strings.HasSuffix(blocker.Scan.Link, blocker.SHA256) {
					t.Fatalf("%+v", blocker.Scan)
				}
			case KindUnscanned:
				if blocker.Scan.State != ScanNone {
					t.Fatalf("%+v", blocker.Scan)
				}
			case KindUnknownBuild:
				if blocker.GameSHA256 != plan.GameSHA256 || len(blocker.TestedBuilds) != 1 {
					t.Fatalf("%+v", blocker)
				}
			}
			// A decision for another file or finding does not count.
			var wrong Decisions
			other := blocker
			other.SHA256, other.GameSHA256 = strings.Repeat("0", 64), strings.Repeat("0", 64)
			if !wrong.Accept(other) {
				t.Fatal("not recorded")
			}
			_, err = w.Apply(t.Context(), plan, wrong, nil)
			wantKind(t, err, test.kind)

			var decisions Decisions
			decisions.Accept(blocker)
			_, err = w.Apply(t.Context(), plan, decisions, nil)
			must(t, err)
			if w.github.count(releaseURL(repo, "v1.0.0")) != 3 || w.releases == nil {
				t.Fatalf("requests %v", w.github.requests)
			}
			// It does not carry over to the next version.
			_, err = w.apply(change(modID, "1.1.0"), decisions)
			wantKind(t, err, test.kind)
			// Scan decisions are recorded, so a repair does not ask again.
			if test.kind != KindUnknownBuild {
				_, err = w.apply(change(modID, "1.0.0"), Decisions{})
				must(t, err)
			}
		})
	}
}

// The author publishes other bytes under a version that the player accepted for
// an untested game.
func TestBuildDecisionHoldsForOneFile(t *testing.T) {
	w := newWorld(t)
	p := mod(modID, "1.0.0")
	p.exes = []string{strings.Repeat("b", 64)}
	w.publish(repo, "v1.0.0", p)
	_, err := w.apply(change(modID, "1.0.0"), Decisions{})
	first := wantKind(t, err, KindUnknownBuild).Blockers[0]
	var decisions Decisions
	if !decisions.Accept(first) || decisions.Accept(Blocker{Kind: KindUnknownBuild, Mod: modID, Version: "1.0.0", GameSHA256: first.GameSHA256}) {
		t.Fatalf("%+v", decisions)
	}
	p.files = map[string]string{"Scripts/main.lua": "print('something else')"}
	w.publish(repo, "v1.0.0", p)
	w.restart(w.dir)
	must(t, os.RemoveAll(filepath.Join(w.dir, "cache")))
	_, err = w.apply(change(modID, "1.0.0"), decisions)
	second := wantKind(t, err, KindUnknownBuild).Blockers[0]
	if second.SHA256 == first.SHA256 || len(second.SHA256) != 64 || w.exists("mtmod") {
		t.Fatalf("%+v", second)
	}
	decisions.Accept(second)
	_, err = w.apply(change(modID, "1.0.0"), decisions)
	must(t, err)
}

func TestPlanBlockers(t *testing.T) {
	kinds := func(plan *Plan) (kinds []Kind) {
		for _, b := range plan.Blockers {
			kinds = append(kinds, b.Kind)
		}
		return kinds
	}
	only := func(t *testing.T, w *world, c Change, kind Kind) Blocker {
		t.Helper()
		plan := w.planFor(c)
		if got := kinds(plan); !slices.Equal(got, []Kind{kind}) {
			t.Fatalf("blockers %v, want %s", got, kind)
		}
		_, err := w.Apply(t.Context(), plan, Decisions{}, nil)
		if failure := wantKind(t, err, kind); failure.Step != StepCheck {
			t.Fatalf("%+v", failure)
		}
		if len(w.github.requests) != 0 && kind != KindChangedFiles && kind != KindRepositoryChanged {
			t.Fatal("downloaded before the check")
		}
		return plan.Blockers[0]
	}
	t.Run("game running", func(t *testing.T) {
		w := newWorld(t)
		w.game = true
		only(t, w, change(modID, "1.0.0"), KindGameRunning)
		_, err := w.Remove(t.Context(), w.root, modID)
		wantKind(t, err, KindGameRunning)
	})
	t.Run("foreign loader", func(t *testing.T) {
		w := newWorld(t)
		w.write(win64+"dwmapi.dll", "old")
		w.write(win64+"ue4ss/UE4SS.dll", "old")
		w.write(win64+"ue4ss/UE4SS.log", "old")
		if b := only(t, w, change(modID, "1.0.0"), KindForeignLoader); !slices.Equal(b.Files, []string{win64 + "dwmapi.dll", win64 + "ue4ss"}) {
			t.Fatal(b.Files)
		}
	})
	t.Run("built-in mod", func(t *testing.T) {
		w := newWorld(t)
		w.write(luaDir+"mods.txt", "Keybinds : 1\n")
		if b := only(t, w, change(modID, "1.0.0"), KindForeignLoader); !slices.Equal(b.Files, []string{luaDir + "mods.txt"}) {
			t.Fatal(b.Files)
		}
	})
	t.Run("a log is no loader", func(t *testing.T) {
		w := newWorld(t)
		w.write(win64+"ue4ss/UE4SS.log", "old")
		if files := w.status().ForeignFiles; len(files) != 0 {
			t.Fatal(files)
		}
	})
	t.Run("unknown build", func(t *testing.T) {
		w := newWorld(t)
		c := change(modID, "1.0.0")
		c.GameBuild, c.TestedBuilds = "0.7.22-B1200", []string{"0.7.21-B1194"}
		// Plan can only warn: there is no file yet that the player could accept.
		if plan := w.planFor(c); !plan.Untested || len(plan.Blockers) != 0 {
			t.Fatalf("%+v", plan)
		}
		c.GameBuild = c.TestedBuilds[0]
		if plan := w.planFor(c); plan.Untested {
			t.Fatalf("%+v", plan)
		}
	})
	t.Run("changed files", func(t *testing.T) {
		w := newWorld(t)
		w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
		w.install(modID, "1.0.0")
		w.write(modFile(modID, "Scripts/main.lua"), "mine")
		if b := only(t, w, change(modID, "1.0.0"), KindChangedFiles); !slices.Equal(b.Files, []string{modFile(modID, "Scripts/main.lua")}) {
			t.Fatal(b.Files)
		}
		removed, err := w.Remove(t.Context(), w.root, modID)
		must(t, err)
		if !slices.Equal(removed.KeptFiles, []string{modFile(modID, "Scripts/main.lua")}) || w.read(removed.KeptFiles[0]) != "mine" {
			t.Fatalf("%+v", removed)
		}
	})
	t.Run("repository taken over", func(t *testing.T) {
		w := newWorld(t)
		w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
		w.install(modID, "1.0.0")
		c := change(modID, "1.0.0")
		c.RepositoryID = "1"
		only(t, w, c, KindRepositoryChanged)
	})
	t.Run("managed elsewhere", func(t *testing.T) {
		w := newWorld(t)
		w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
		w.install(modID, "1.0.0")
		w.github.requests = nil
		profile := w.profile()
		w.restart(filepath.Join(t.TempDir(), "other"))
		if status := w.status(); status.ManagedBy != profile || len(status.Mods) != 0 {
			t.Fatalf("%+v", status)
		}
		if b := only(t, w, change(modID, "1.0.0"), KindManagedElsewhere); b.Owner != profile {
			t.Fatal(b.Owner)
		}
	})
	t.Run("downgrade and nonsense", func(t *testing.T) {
		w := newWorld(t)
		w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
		w.install(modID, "1.0.0")
		_, err := w.Plan(t.Context(), w.root, change(modID, "0.9.0"))
		wantKind(t, err, KindDowngrade)
		_, err = w.Plan(t.Context(), w.root, change(modID, "latest"))
		wantKind(t, err, KindInvalid)
		_, err = w.Plan(t.Context(), t.TempDir(), change(modID, "1.0.0"))
		wantKind(t, err, KindNotGameFolder)
		_, err = w.Plan(t.Context(), filepath.Join(w.root, "missing"), change(modID, "1.0.0"))
		wantKind(t, err, KindNotGameFolder)
	})
}

func TestDownloadFailures(t *testing.T) {
	address := releaseURL(repo, "v1.0.0")
	t.Run("offline", func(t *testing.T) {
		w := newWorld(t)
		w.github.offline = true
		_, err := w.apply(change(modID, "1.0.0"), Decisions{})
		if failure := wantKind(t, err, KindOffline); failure.Step != StepDownload || failure.Host != "github.com" {
			t.Fatalf("%+v", failure)
		}
	})
	t.Run("not published", func(t *testing.T) {
		w := newWorld(t)
		_, err := w.apply(change(modID, "1.0.0"), Decisions{})
		if failure := wantKind(t, err, KindDownloadFailed); failure.HTTPStatus != 404 {
			t.Fatalf("%+v", failure)
		}
	})
	t.Run("cut off", func(t *testing.T) {
		w := newWorld(t)
		w.github.answer[address] = func(req *http.Request) (*http.Response, error) {
			resp := reply(req, 200, []byte("half"))
			resp.ContentLength = 8
			resp.Body = http.NoBody
			resp.Body = failingBody{}
			return resp, nil
		}
		_, err := w.apply(change(modID, "1.0.0"), Decisions{})
		wantKind(t, err, KindDownloadFailed)
	})
	t.Run("canceled", func(t *testing.T) {
		w := newWorld(t)
		w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
		for _, at := range []Step{StepCheck, StepDownload, StepVerify} {
			ctx, cancel := context.WithCancel(t.Context())
			_, err := w.Apply(ctx, w.planFor(change(modID, "1.0.0")), Decisions{}, func(p Progress) {
				if p.Step == at {
					cancel()
				}
			})
			cancel()
			wantKind(t, err, KindCanceled)
			if w.exists("mtmod") {
				t.Fatal("installed")
			}
		}
		// From the last step on it is too late.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, err := w.Apply(ctx, w.planFor(change(modID, "1.0.0")), Decisions{}, func(p Progress) {
			if p.Step == StepInstall {
				cancel()
			}
		})
		must(t, err)
	})
	t.Run("redirects", func(t *testing.T) {
		w := newWorld(t)
		w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
		data := w.github.files[address]
		to := func(target string) func(*http.Request) (*http.Response, error) {
			return func(req *http.Request) (*http.Response, error) {
				resp := reply(req, http.StatusFound, nil)
				resp.Header.Set("Location", target)
				return resp, nil
			}
		}
		for _, bad := range []string{"https://evil.test/x", "http://github.com/x", "https://api.github.com/x"} {
			w.github.answer[address] = to(bad)
			_, err := w.apply(change(modID, "1.0.0"), Decisions{})
			wantKind(t, err, KindDownloadFailed)
		}
		w.github.answer[address] = to("https://release-assets.githubusercontent.com/x?sig=1")
		w.github.set("https://release-assets.githubusercontent.com/x?sig=1", data)
		w.install(modID, "1.0.0")
	})
	t.Run("loader", func(t *testing.T) {
		w := newWorld(t)
		w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
		w.loaderReady = func(string) bool { return false }
		w.github.set(UE4SSURL, []byte("not UE4SS"))
		_, err := w.apply(change(modID, "1.0.0"), Decisions{})
		if failure := wantKind(t, err, KindDownloadFailed); failure.Step != StepDownload || w.exists("mtmod") {
			t.Fatalf("%+v", failure)
		}
		_, err = New(Options{Dir: t.TempDir(), UE4SSArchive: w.path(win64 + "MotorTown-Win64-Shipping.exe")})
		if err == nil {
			t.Fatal("accepted a wrong UE4SS archive")
		}
	})
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }
func (failingBody) Close() error             { return nil }

func TestReleaseReplaced(t *testing.T) {
	w := newWorld(t)
	w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
	w.install(modID, "1.0.0")
	other := mod(modID, "1.0.0")
	other.files["extra.lua"] = "new"
	w.publish(repo, "v1.0.0", other)
	_, err := w.apply(change(modID, "1.0.0"), Decisions{})
	failure := wantKind(t, err, KindReleaseReplaced)
	if new(Decisions).Accept(failure.Blockers[0]) || w.exists(modFile(modID, "extra.lua")) {
		t.Fatal("installed other bytes")
	}
}

func TestRepositoryIdentity(t *testing.T) {
	w := newWorld(t)
	w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
	w.install(modID, "1.0.0")

	// Renamed: the old address still leads to the release, which has a new name.
	w.github.set(releaseURL(repo, "v1.1.0"), zipped(t, w.release("author/better-name", "v1.1.0", []pack{mod(modID, "1.1.0")})))
	result, err := w.apply(change(modID, "1.1.0"), Decisions{})
	must(t, err)
	if result.Repository != "author/better-name" || result.RepositoryID != attesttest.RepositoryID {
		t.Fatalf("%+v", result)
	}
	if got, _ := w.status().Mod(modID); got.Repository != "author/better-name" {
		t.Fatalf("%+v", got)
	}

	// Another repository under a name that was trusted before, and one that
	// offers a mod of somebody else.
	stranger := func(c *attesttest.Claims) { c.RepositoryID = "1" }
	for _, name := range []string{"author/better-name", "stranger/mods"} {
		w.github.set(releaseURL(name, "v1.2.0"), zipped(t, w.release(name, "v1.2.0", []pack{mod(modID, "1.2.0"), mod(otherID, "1.2.0")}, stranger)))
		c := change(modID, "1.2.0")
		c.Repository = name
		_, err = w.apply(c, Decisions{})
		wantKind(t, err, KindRepositoryChanged)
	}
	c := change(otherID, "1.2.0")
	c.Repository = "author/better-name"
	_, err = w.apply(c, Decisions{})
	wantKind(t, err, KindRepositoryChanged)
	// The launcher remembers the ID when nothing is installed any more.
	_, err = w.Remove(t.Context(), w.root, modID)
	must(t, err)
	c.RepositoryID = attesttest.RepositoryID
	_, err = w.apply(c, Decisions{})
	wantKind(t, err, KindRepositoryChanged)
}

func TestApplyChecksEverythingAgain(t *testing.T) {
	setup := func(t *testing.T) *world {
		w := newWorld(t)
		w.publish(repo, "v1.0.0", mod(modID, "1.0.0"), mod(otherID, "1.0.0"))
		return w
	}
	during := func(w *world, step Step, action func()) error {
		done := false
		_, err := w.Apply(w.t.Context(), w.planFor(change(modID, "1.0.0")), Decisions{}, func(p Progress) {
			if p.Step == step && !done {
				done = true
				action()
			}
		})
		return err
	}
	for name, test := range map[string]struct {
		kind   Kind
		action func(*world)
	}{
		"game started": {KindGameRunning, func(w *world) { w.game = true }},
		"game updated": {KindStateChanged, func(w *world) { exetest.WriteClient(w.t, w.root, []byte("game 2"), "dwmapi.dll") }},
		"mods changed": {KindStateChanged, func(w *world) {
			data, err := os.ReadFile(w.path(".mtpm/ownership.json"))
			must(w.t, err)
			must(w.t, os.WriteFile(w.path(".mtpm/ownership.json"), append(data, '\n'), 0600))
		}},
	} {
		for _, step := range []Step{StepCheck, StepInstall} {
			t.Run(name+" at "+string(step), func(t *testing.T) {
				w := setup(t)
				w.install(otherID, "1.0.0")
				failure := wantKind(t, during(w, step, func() { test.action(w) }), test.kind)
				if failure.Step != step || w.exists("mtmod/packages/"+modID) {
					t.Fatalf("%+v", failure)
				}
			})
		}
	}
	t.Run("download replaced on disk", func(t *testing.T) {
		w := setup(t)
		must(t, during(w, StepVerify, func() {
			must(t, os.WriteFile(w.releases.file(releaseURL(repo, "v1.0.0"), ".bin"), []byte("evil"), 0600))
		}))
		if w.read(modFile(modID, "Scripts/main.lua")) != "print('1.0.0')" {
			t.Fatal("installed bytes that were not verified")
		}
	})
	t.Run("busy", func(t *testing.T) {
		w := setup(t)
		must(t, during(w, StepVerify, func() {
			_, err := w.Remove(t.Context(), w.root, modID)
			wantKind(t, err, KindBusy)
			_, err = w.Repair(t.Context(), w.root)
			wantKind(t, err, KindBusy)
			_, err = w.Apply(t.Context(), &Plan{}, Decisions{}, nil)
			wantKind(t, err, KindBusy)
		}))
		err := during(w, StepInstall, func() {
			tx, err := install.Begin(t.Context(), install.Target{Root: w.root})
			must(t, err)
			t.Cleanup(func() { tx.Close() })
		})
		wantKind(t, err, KindBusy)
	})
}

func TestDependencies(t *testing.T) {
	needs := func(id, version, needed string) pack {
		p := mod(id, version)
		p.needs = map[string]string{"author.lib": needed}
		return p
	}
	w := newWorld(t)
	w.publish(repo, "v1.0.0", needs(modID, "1.0.0", "1.0.0"), mod("author.lib", "1.0.0"))
	w.publish(repo, "v1.1.0", mod(modID, "1.1.0"))
	w.publish(repo, "v1.2.0", needs(otherID, "1.2.0", "2.0.0"))
	w.publish(repo, "v2.0.0", mod("author.lib", "2.0.0"))
	result := w.install(modID, "1.0.0")
	if !slices.Equal(result.Dependencies, []Dependency{{"author.lib", "1.0.0"}}) {
		t.Fatalf("%+v", result)
	}
	if got := w.read("mtmod/runtime-index.json"); !strings.Contains(got, `"mods":["author.lib","author.lights"],"dependencies":{"author.lights":["author.lib"]}`) {
		t.Fatal(got)
	}
	if lib, _ := w.status().Mod("author.lib"); !lib.Dependency || !slices.Equal(lib.NeededBy, []string{modID}) {
		t.Fatalf("%+v", lib)
	}
	_, err := w.Remove(t.Context(), w.root, "author.lib")
	if failure := wantKind(t, err, KindModConflict); !slices.Equal(failure.Blockers[0].Mods, []string{modID}) {
		t.Fatalf("%+v", failure)
	}
	// Two mods need different versions of it.
	_, err = w.apply(change(otherID, "1.2.0"), Decisions{})
	wantKind(t, err, KindModConflict)
	// The update no longer needs it, and then its own release is found by tag.
	if result = w.install(modID, "1.1.0"); !slices.Equal(result.Removed, []string{"author.lib"}) || w.exists("mtmod/packages/author.lib") {
		t.Fatalf("%+v", result)
	}
	if result = w.install(otherID, "1.2.0"); !slices.Equal(result.Dependencies, []Dependency{{"author.lib", "2.0.0"}}) {
		t.Fatalf("%+v", result)
	}
	removed, err := w.Remove(t.Context(), w.root, otherID)
	must(t, err)
	if !slices.Equal(removed.Removed, []string{"author.lib", otherID}) {
		t.Fatalf("%+v", removed)
	}
}

func TestIncompatibleMod(t *testing.T) {
	w := newWorld(t)
	w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
	exetest.WriteClient(t, w.root, []byte("no loader"), "other.dll")
	w.publish(repo, "v1.0.0", mod(modID, "1.0.0"))
	_, err := w.apply(change(modID, "1.0.0"), Decisions{})
	wantKind(t, err, KindIncompatible)
}
