# Hot reload

After this page you edit Lua, run one command and see the result without restarting the
game or the server.

The loop:

```sh
mtpm add --dev ../hello-mod                  # once, in the game or server folder
# edit files in ../hello-mod
mtmod reload you.hello-mod --root "$GAME"    # after every change
```

`GAME` is the folder that contains `MotorTown/`, the game's or the server's. In that
folder you can leave `--root` out. `mtpm` and `mtmod` run on the same machine as that
folder, or on one that has it mounted. Both are on the
[releases page](https://github.com/rafal-zelek/motortown-mod-federation/releases).

- [Set up once](#set-up-once)
- [What a reload does](#what-a-reload-does)
- [When you must restart](#when-you-must-restart)
- [A mod with a DLL](#a-mod-with-a-dll)
- [Settings](#settings)
- [Finish](#finish)

## Set up once

Do this with the game or server stopped, in its folder.

```sh
mtpm init
```

For the game client, `init` finds the client by itself; `--target client` says it
explicitly. Then add to `motortown.toml`, in the same folder:

```toml
[runtime]
hot_reload = true
```

Now install your working copy: the folder with your `creator-release.toml`. It needs no
release, no commit and no scan.

```sh
mtpm add --dev ../hello-mod
```

```text
you.hello-mod@0.1.0-dev DEV (unverified, from /home/you/hello-mod)
…
Hot reload is on (runtime.hot_reload = true): the host accepts local mtmod reload requests. UE4SS 4.0.0 consoles and its own reload triggers stay disabled. Mods run with the game's full privileges.
Restart required: package files changed
```

(`/home/you/hello-mod` stands for your folder.) Then start the game or server.

- The finished files are in `mod/` next to the recipe. For another folder, the one you
  give to `mtmod bundle`, add `--build FOLDER`.
- A recipe with several `[[mods]]` installs those for this folder's target, client or
  server.
- `--feature` and `--config` work as for [any mod](mtpm.md#add).

`DEV` means that nobody verified the mod: it is whatever is in your folder.
[What that allows](security-model.md#dev-mods)

### What this changes

The host gets two more files and another `main.lua`, and reads requests from
`mtmod/control/`. UE4SS settings stay the same: its own hot reload and consoles stay off.
While it is on, anyone who can write to the game folder can swap a running mod's code
without a restart.

## What a reload does

```sh
mtmod reload you.hello-mod --root "$GAME"
```

```text
you.hello-mod DEV (unverified, from /home/you/hello-mod): 2 files updated
you.hello-mod reloaded
```

`mtmod` packs your working copy as `bundle` does, brings the changed, new and deleted
files to the game folder and asks the host to reload. It runs no build: build a DLL
first. If the recipe or a file in it is wrong, nothing changes.

A mod that `mtpm` installed from a release is only reloaded.

The host loads the new code first. If that works, it stops the old timers and hooks and
starts the new ones.

| | |
| --- | --- |
| read again | `Scripts/`, `require`d modules, `mtmod-runtime.json`, `mtmod/config/<id>.json` |
| stays | `mtmod/data/<id>/`, game objects, other mods |
| starts from zero | Lua globals and locals, timers, hooks |

The file's top level runs again on every reload, so a counter or a log line there repeats.

### The log

`MotorTown/Binaries/Win64/ue4ss/UE4SS.log` in the game folder.

```sh
tail -f "$GAME/MotorTown/Binaries/Win64/ue4ss/UE4SS.log"      # Linux, Wine
```

```powershell
Get-Content "$env:GAME\MotorTown\Binaries\Win64\ue4ss\UE4SS.log" -Wait -Tail 20   # not run
```

### A reload that fails

`mtmod` exits with 1 and prints the Lua error. The old code keeps running.

```text
runtime refused reload: …/mtmod/mods/you.hello-mod/Scripts/main.lua:29: boom
```

Whatever the new code did before it failed, such as writing a file, stays done. Fix it
and reload again.

| Message | Meaning |
| --- | --- |
| `reload acknowledgement unavailable; no successful reload confirmed` | nothing answered in 10 s: the game is not running, is busy (`--timeout 30s`), or was started before hot reload was on |
| `exact mod id is not active: …` | the mod failed when the game started, or is not installed. Fix it and restart |
| `refusing to overwrite modified or unowned file …` | someone edited the file in the game folder. Move it away, or put the old content back, and reload |
| `reload requires [runtime] hot_reload = true …` | the folder has no hot reload, or `--root` is wrong |

## When you must restart

Restart the game or server after:

- the mod failed at start: a reload cannot bring it up;
- a new or removed mod, or a changed `mtmod/runtime-index.json`;
- turning hot reload on or off, or an update of the host or UE4SS;
- a mod that needs another mod than before.

A changed DLL needs no restart.

## A mod with a DLL

Every reload, also one that changes only Lua, starts a fresh copy of the DLL with its
variables at their first values. What the old copy has to do depends on the DLL:

- **It only answers calls.** Nothing to do, as in
  [hello-native](../examples/hello-native/README.md).
- **It keeps something between calls**: a thread, a socket, a file, a hook, a game pointer.
  Then it needs `MTMOD_SHUTDOWN` from [`mtmod.hpp`](../native/mtmod.hpp), which stops and
  releases all of it, as in [hello-worker](../examples/hello-worker/README.md); in Rust it
  is [`mtmod::shutdown!`](../examples/hello-rust-sqlite/README.md). Without it
  the old thread runs on beside the new one. Federation cannot detect that.

```cpp
MTMOD_SHUTDOWN {
    if (!worker) return;   // never started
    stopping = true;
    worker->join();
}
```

The order of a reload:

1. The new Lua file runs and the new DLL is opened. None of your functions is called, but
   its static constructors run, so do not start anything there.
2. The new timers and hooks are registered, still silent.
3. `MTMOD_SHUTDOWN` of the old copy runs, on the game thread. The game waits, so be quick,
   and do not wait for a thread that itself waits for the game.
4. The old timers and hooks go. The new ones may call the new copy.

An error in steps 1 and 2 leaves the old copy untouched. If the old copy cannot stop, it
says so with `lua.fail("a job is still running")` or a C++ exception. The reload is refused
and the old copy stays in use, so fail before you stop anything:

```text
runtime refused reload: …: the running DLL refused to shut down: a job is still running
```

The next reload asks again. Once it worked, it is not run a second time.

- **It is also called once when the game or server quits in an orderly way**, on the game
  thread, when Unreal ends the play of its actors. Nothing of the mod runs after that, and
  a refusal is only logged. Not on a map change, such as leaving to the menu: the DLL goes
  on.
- **That is not a guarantee.** A crash, a killed process or a closed console may never call
  it, so save what matters as you go. Threads that still run then end with the process.
- **Never join a thread in `DllMain` or in a static destructor**: Windows runs both while
  the process ends, and the join can hang it. Keep a `std::thread` behind a pointer.
- **State that must survive** has to live outside the old copy. Where is up to you: hand it
  over through Lua, or keep it in a file, SQLite or another database, for example in the
  mod's own folder, [`data_root`](lua-api.md#data_root). Flush and close it in
  `MTMOD_SHUTDOWN`; the new copy opens it in its start function.
- **Worker threads** never call Lua or the game.
- **The old copy stays in memory** until the game stops. If something still pointed into
  it, unloading it would crash the game; keeping it costs only memory.
- **The DLL runs from a copy** in its own folder, such as `native/hello.mtmod-1.dll` for
  `native/hello.dll`, so it still finds files beside itself. Do not rely on its file name.
  Each start of the game and each reload makes one. The next start deletes the old ones,
  and `mtpm` ignores them. The game must be able to write to `mtmod/mods/<id>/`.

## Settings

The host reads `mtmod/config/<id>.json` on every reload. For a working copy, set the value
in `motortown.toml` and reload:

```toml
[dependencies.'you.hello-mod'.config]
interval_seconds = 5
```

```text
you.hello-mod DEV (unverified, from /home/you/hello-mod): mtmod/config/you.hello-mod.json updated
you.hello-mod reloaded
```

A changed default in the recipe reaches the game the same way. For a mod from a release,
run `mtpm install` before the reload. It prints `Restart required: package files changed`;
for a changed setting of a running mod the reload is enough.

If you edit the JSON by hand, `mtpm` and `mtmod` then stop with
`refusing to overwrite modified setting "/config" …`. Keep a copy and put it back;
deleting the file does not help.

## Finish

Stop the game. To switch to your release, once it is
[published](authors.md#publish), run in the game folder:

```sh
mtpm add https://github.com/you/hello-mod@0.1.0
```

It replaces the working copy and keeps your settings and `mtmod/data/`. A setting that the
release does not have must go from `motortown.toml` first. `mtpm add --dev ../hello-mod`
switches back. `mtpm remove you.hello-mod` removes the mod.

To turn hot reload off, set `hot_reload = false` and run `mtpm install`. It refuses as long
as a DEV mod is installed.

A folder set up [by hand](install-by-hand.md) has no `mtpm` records, so `mtmod reload` only
reloads what you copied there.

**Ship** your repository, not the game folder: raise `version` and
[publish](authors.md#publish). `dist/` does not belong in Git. Players and
servers get hot reload only if they turn it on.

## What was checked

The commands ran on macOS in stand-in game folders with the real UE4SS archive: `hello-mod`,
`hello-native` and `hello-rust-sqlite`, the last with libraries built for macOS, and the switch to a release and back with a test release of
`motortown-companion`. The installed host ran in a test process with stand-ins for the
UE4SS functions; it opens a DLL but does not run it. Another
test [reloads DLLs with real threads](native-mods.md#what-was-checked); the exit is a
stand-in there. A test in CI replaces files next to a loaded
DLL on Windows. Not run: the real game or server and its exit, Wine, the commands on
this page on Windows, PowerShell.
