package client

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe/exetest"
)

func installed(t *testing.T) *world {
	w := newWorld(t)
	w.publish(repo, "v1.0.0", mod(modID, "1.0.0"), mod(otherID, "1.0.0"))
	w.install(modID, "1.0.0")
	return w
}

func TestStatusOfAnEmptyGame(t *testing.T) {
	w := newWorld(t)
	status := w.status()
	if len(status.Mods) != 0 || status.NeedsRepair() || status.GameSHA256 == "" || status.Loader.Installed {
		t.Fatalf("%+v", status)
	}
	if w.exists(".mtpm") || w.exists("mtmod") {
		t.Fatal("status wrote to the game folder")
	}
	if _, err := json.Marshal(status); err != nil {
		t.Fatal(err)
	}
	_, err := w.Status(t.Context(), "")
	wantKind(t, err, KindNotGameFolder)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = w.Status(ctx, w.root)
	wantKind(t, err, KindCanceled)
}

func TestStatusOfDamagedMods(t *testing.T) {
	w := installed(t)
	w.write(modFile(modID, "debug.log"), "added")
	w.game = true
	status := w.status()
	if got, _ := status.Mod(modID); got.State != FilesOK || len(got.Files) != 1 || got.Files[0].Kind != FileAdded || status.NeedsRepair() || !status.GameRunning {
		t.Fatalf("%+v", status)
	}
	w.game = false
	must(t, os.Remove(w.path(modFile(modID, "Scripts/main.lua"))))
	must(t, os.Remove(w.path(win64+"dwmapi.dll")))
	status = w.status()
	got, _ := status.Mod(modID)
	if got.State != FilesChanged || !status.NeedsRepair() || len(status.Loader.Files) != 1 || status.Loader.Files[0].Kind != FileMissing {
		t.Fatalf("%+v", status)
	}
	must(t, os.Remove(w.path(modFile(modID, "debug.log"))))
	plan := w.planFor(got.Reinstall())
	if plan.Action != ActionReinstall {
		t.Fatalf("%+v", plan)
	}
	_, err := w.Apply(t.Context(), plan, Decisions{}, nil)
	must(t, err)
	if status = w.status(); status.NeedsRepair() {
		t.Fatalf("%+v", status)
	}
}

func TestStatusAfterAGameReinstall(t *testing.T) {
	w := installed(t)
	w.install(otherID, "1.0.0")
	must(t, os.RemoveAll(w.root))
	exetest.WriteClient(t, w.root, []byte("game 1"), "dwmapi.dll")
	status := w.status()
	got, _ := status.Mod(modID)
	if len(status.Mods) != 2 || got.State != FilesMissing || got.Version != "1.0.0" || !status.NeedsRepair() {
		t.Fatalf("%+v", status)
	}
	_, err := w.apply(got.Reinstall(), Decisions{})
	must(t, err)
	status = w.status()
	if got, _ = status.Mod(modID); got.State != FilesOK {
		t.Fatalf("%+v", status)
	}
	if got, _ = status.Mod(otherID); got.State != FilesMissing {
		t.Fatalf("%+v", status)
	}
	// The host must not be told to start a mod that is not there.
	if index := w.read("mtmod/runtime-index.json"); index != `{"version":1,"target":"client","mods":["author.lights"]}`+"\n" {
		t.Fatal(index)
	}
	_, err = w.Remove(t.Context(), w.root, otherID)
	must(t, err)
}

func TestStatusWithoutRecords(t *testing.T) {
	w := installed(t)
	w.install(otherID, "1.0.0")
	must(t, os.RemoveAll(w.dir))
	w.restart(filepath.Join(t.TempDir(), "new"))
	status := w.status()
	if got, _ := status.Mod(modID); len(status.Mods) != 2 || got.State != FilesUnrecorded || got.Version != "" || len(status.ForeignFiles) != 0 {
		t.Fatalf("%+v", status)
	}
	w.install(modID, "1.0.0")
	if index := w.read("mtmod/runtime-index.json"); index != `{"version":1,"target":"client","mods":["author.lights","author.radio"]}`+"\n" {
		t.Fatal(index)
	}
	for _, id := range []string{otherID, modID} {
		_, err := w.Remove(t.Context(), w.root, id)
		must(t, err)
	}

	// Files without the ownership index belong to nobody.
	w = installed(t)
	must(t, os.RemoveAll(w.path(".mtpm")))
	status = w.status()
	if got, _ := status.Mod(modID); got.State != FilesMissing || len(status.ForeignFiles) == 0 {
		t.Fatalf("%+v", status)
	}
}

func TestStatusAfterAGameUpdate(t *testing.T) {
	w := installed(t)
	if got, _ := w.status().Mod(modID); got.GameChanged {
		t.Fatal("changed already")
	}
	exetest.WriteClient(t, w.root, []byte("a new version of the game"), "dwmapi.dll")
	status := w.status()
	if got, _ := status.Mod(modID); !got.GameChanged || status.NeedsRepair() {
		t.Fatalf("%+v", status)
	}
}

func TestRepair(t *testing.T) {
	w := installed(t)
	result, err := w.Repair(t.Context(), w.root)
	must(t, err)
	if result.Interrupted != nil || result.Status.NeedsRepair() {
		t.Fatalf("%+v", result)
	}
	for _, test := range []struct {
		phase    string
		complete bool
	}{{"activating", false}, {"committed", true}} {
		must(t, os.WriteFile(w.path(".mtpm/journal.json"), []byte(`{"Label":"`+modID+`","Phase":"`+test.phase+`","ID":"0123456789abcdef0123456789abcdef"}`), 0600))
		status := w.status()
		if status.Interrupted == nil || status.Interrupted.Mod != modID || status.Interrupted.Complete != test.complete || !status.NeedsRepair() {
			t.Fatalf("%+v", status.Interrupted)
		}
		plan := w.planFor(change(otherID, "1.0.0"))
		if len(plan.Blockers) != 1 || plan.Blockers[0].Kind != KindInterrupted || plan.Blockers[0].Mod != modID {
			t.Fatalf("%+v", plan.Blockers)
		}
		_, err := w.Apply(t.Context(), plan, Decisions{}, nil)
		wantKind(t, err, KindInterrupted)
		_, err = w.Remove(t.Context(), w.root, modID)
		wantKind(t, err, KindInterrupted)
		w.game = true
		_, err = w.Repair(t.Context(), w.root)
		wantKind(t, err, KindGameRunning)
		w.game = false
		w.github.offline = true
		result, err := w.Repair(t.Context(), w.root)
		must(t, err)
		if result.Interrupted == nil || result.Status.Interrupted != nil || result.Status.NeedsRepair() {
			t.Fatalf("%+v", result)
		}
		w.github.offline = false
	}
}
