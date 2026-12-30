package e2e

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
)

const devID = "you.demo"

// devGame is a server folder with a working copy installed in it, a real mtmod
// and, if start was called, the real Lua host.
type devGame struct {
	root, repo, profile, mtmod string
	service                    commands.Service
	lines                      chan string
}

func newDevGame(t *testing.T, recipe string, files map[string]string) *devGame {
	t.Helper()
	source, err := filepath.Abs("../..")
	must(t, err)
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	game := &devGame{root: root, repo: t.TempDir(), profile: filepath.Join(root, "motortown.toml"), mtmod: filepath.Join(t.TempDir(), "mtmod")}
	if runtime.GOOS == "windows" {
		game.mtmod += ".exe"
	}
	run(t, source, "go", "build", "-o", game.mtmod, "./cmd/mtmod")
	must(t, commands.Init(game.profile, "dedicated"))
	write(t, game.profile, append(read(t, game.profile), "\n[runtime]\nhot_reload = true\n"...))
	write(t, filepath.Join(game.repo, "creator-release.toml"), []byte(recipe))
	for name, data := range files {
		game.edit(t, name, data)
	}
	game.service.RuntimeFiles = func(context.Context, string, string, string) (map[string][]byte, error) {
		return map[string][]byte{}, nil
	}
	must(t, game.service.AddDev(t.Context(), game.profile, game.repo, "", commands.Overrides{}))
	return game
}

func (g *devGame) edit(t *testing.T, name, data string) {
	t.Helper()
	name = filepath.Join(g.repo, "mod", filepath.FromSlash(name))
	must(t, os.MkdirAll(filepath.Dir(name), 0755))
	write(t, name, []byte(data))
}

// start runs the installed host with Lua 5.4. MTMOD_TEST_PYTHON is a Python with
// the lupa package; the lua-runtime job of CI sets it.
func (g *devGame) start(t *testing.T) {
	t.Helper()
	python := os.Getenv("MTMOD_TEST_PYTHON")
	if python == "" {
		t.Skip("MTMOD_TEST_PYTHON is not set")
	}
	script, err := filepath.Abs("../../runtime/tests/serve.py")
	must(t, err)
	command := exec.Command(python, script, g.root)
	command.Stderr = os.Stderr
	input, err := command.StdinPipe()
	must(t, err)
	output, err := command.StdoutPipe()
	must(t, err)
	must(t, command.Start())
	g.lines = make(chan string, 1000)
	go func() {
		defer close(g.lines)
		for scanner := bufio.NewScanner(output); scanner.Scan(); {
			g.lines <- scanner.Text()
		}
	}()
	t.Cleanup(func() {
		input.Close()
		for range g.lines {
		}
		if err := command.Wait(); err != nil {
			t.Errorf("host: %v", err)
		}
	})
	g.prints(t, "host started")
}

func (g *devGame) prints(t *testing.T, want string) {
	t.Helper()
	timeout := time.After(20 * time.Second)
	var seen []string
	for {
		select {
		case line, ok := <-g.lines:
			if !ok {
				t.Fatalf("the host stopped; it printed %q", seen)
			}
			if strings.Contains(line, want) {
				return
			}
			seen = append(seen, line)
		case <-timeout:
			t.Fatalf("the host never printed %q, only %q", want, seen)
		}
	}
}

func (g *devGame) reload(t *testing.T) (string, error) {
	t.Helper()
	output, err := exec.Command(g.mtmod, "reload", devID, "--root", g.root).CombinedOutput()
	return string(output), err
}

const devLuaRecipe = `[mod]
id = "you.demo"
name = "Demo"
version = "0.1.0"
repository = "you/demo"
[compatibility]
mod_loader = "1.x"
[entrypoints]
lua = "Scripts/main.lua"
`

func TestDevLoopReachesTheRunningHost(t *testing.T) {
	speak := func(word string) string {
		return `local part = require("part")
LoopInGameThreadWithDelay(10, function() print("` + word + ` " .. part) end)
`
	}
	game := newDevGame(t, devLuaRecipe, map[string]string{"Scripts/main.lua": speak("first"), "Scripts/part.lua": `return "one"`})
	game.start(t)
	game.prints(t, "first one")
	data := filepath.Join(game.root, "mtmod/data", devID, "save.txt")
	write(t, data, []byte("mine"))

	game.edit(t, "Scripts/main.lua", speak("second"))
	game.edit(t, "Scripts/part.lua", `return "two"`)
	out, err := game.reload(t)
	if err != nil || !strings.Contains(out, "DEV (unverified, from "+game.repo+"): 2 files updated") || !strings.Contains(out, devID+" reloaded") {
		t.Fatalf("%v: %s", err, out)
	}
	game.prints(t, "second two")

	// Broken code is refused; the version before keeps running until the fix.
	game.edit(t, "Scripts/main.lua", "this is not Lua")
	if out, err := game.reload(t); err == nil || !strings.Contains(out, "runtime refused reload") {
		t.Fatalf("%v: %s", err, out)
	}
	game.prints(t, "second two")
	game.edit(t, "Scripts/main.lua", speak("third"))
	if out, err := game.reload(t); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	game.prints(t, "third two")
	if string(read(t, data)) != "mine" {
		t.Fatal("a reload changed the mod's data")
	}
	must(t, game.service.Inspect(t.Context(), game.profile, false, false, false))
	must(t, game.service.Doctor(game.profile))
}

func TestDevReloadOfChangedDLL(t *testing.T) {
	const main = `local sample = assert(package.loadlib(mtmod_context.native_path, "demo_sample"))
LoopInGameThreadWithDelay(10, sample)
`
	native := strings.Replace(devLuaRecipe, "lua = ", "native = \"native/demo.dll\"\nlua = ", 1)
	for name, test := range map[string]struct{ contract, want string }{
		"plain":       {"", "restart required: native binary has no cooperative stateless sampler contract"},
		"cooperative": {"[native_reload]\ncontract = \"stateless-sampler-v1\"\nsymbol = \"demo_sample\"\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			game := newDevGame(t, native+test.contract, map[string]string{"Scripts/main.lua": main, "native/demo.dll": "one"})
			game.start(t)
			game.edit(t, "Scripts/main.lua", main+`print("new Lua, old DLL")`)
			if out, err := game.reload(t); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			game.prints(t, "new Lua, old DLL")
			game.edit(t, "native/demo.dll", "two")
			out, err := game.reload(t)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(out, test.want)) {
				t.Fatalf("%v: %s", err, out)
			}
			must(t, game.service.Doctor(game.profile))
		})
	}
}
