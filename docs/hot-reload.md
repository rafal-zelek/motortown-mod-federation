# Hot reload

After this page you edit Lua, run one command and see the result without restarting the
game or the server.

The loop, from your mod's repository:

```sh
cp -R mod/. "$GAME/mtmod/mods/$ID/"
mtmod reload "$ID" --root "$GAME"
tail -n 20 "$GAME/MotorTown/Binaries/Win64/ue4ss/UE4SS.log"
```

`GAME` is the folder that contains `MotorTown/`, the game's or the server's. `ID` is your
mod's id. `mtmod` runs on the same machine as that folder, or on one that has it mounted.
[`mtmod`](mtmod.md) is on the
[releases page](https://github.com/rafal-zelek/motortown-mod-federation/releases).

- [Set up once](#set-up-once)
- [What a reload does](#what-a-reload-does)
- [When you must restart](#when-you-must-restart)
- [Settings](#settings)
- [Finish](#finish)

## Set up once

Do this with the game or server stopped. There are two ways. `mtpm` cannot install a
folder or a ZIP from your disk.

### The mod has a release

A test release such as `v0.1.0-rc.1` is enough ([publish](authors.md#publish)). In the
game or server folder:

```sh
./mtpm init
./mtpm add https://github.com/you/mods@0.1.0-rc.1
```

For the game client, `init` finds the client by itself; `--target client` says it
explicitly. Then add to `motortown.toml`, in the same folder:

```toml
[runtime]
hot_reload = true
```

```sh
./mtpm install
```

It prints this among other lines. Then start the game or server.

```text
Hot reload is on (runtime.hot_reload = true): the host accepts local mtmod reload requests. UE4SS 4.0.0 consoles and its own reload triggers stay disabled. Mods run with the game's full privileges.
Restart required: package files changed
```

### The mod has no release yet

Set up the folder [by hand](install-by-hand.md), with your own bundle as the mod. In your
repository, with a commit:

```sh
mtmod bundle ./mod --output dist
unzip -q dist/dedicated.zip -d package      # client.zip for the game
```

Copy `package/payload/` to `mtmod/mods/<id>/` and `package/effective-config.json` to
`mtmod/config/<id>.json`. `mtmod bundle` from Federation `v0.0.1-rc.8` or older leaves
that file empty; see [install by hand](install-by-hand.md#four-text-files).

Then turn hot reload on. `S` is the `runtime` folder of the Federation source ZIP from
that page:

```sh
W="$GAME/MotorTown/Binaries/Win64"
cp $S/lua/dev.lua $S/lua/native-reload.lua "$W/ue4ss/Mods/MTModHost/Scripts/"
cp $S/entrypoints/hot-reload.lua "$W/ue4ss/Mods/MTModHost/Scripts/main.lua"
mkdir -p "$GAME/mtmod/control"
```

### What this changes

The host gets two more files and another `main.lua`, and reads requests from
`mtmod/control/`. UE4SS settings stay the same: its own hot reload and consoles stay off.
While it is on, anyone who can write to the game folder can swap a running mod's code
without a restart.

## What a reload does

```sh
cp -R mod/. "$GAME/mtmod/mods/$ID/"
mtmod reload "$ID" --root "$GAME"
```

```text
you.hello-mod reloaded
```

`cp` does not delete files that you removed or renamed. On Windows PowerShell, not run:

```powershell
Copy-Item -Recurse -Force mod\* "$env:GAME\mtmod\mods\$env:ID\"
mtmod.exe reload $env:ID --root $env:GAME
```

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

Whatever the new code did before it failed, such as writing a file, stays done. Fix it,
copy and reload again.

| Message | Meaning |
| --- | --- |
| `reload acknowledgement unavailable; no successful reload confirmed` | nothing answered in 10 s: the game is not running, is busy (`--timeout 30s`), or was started before hot reload was on |
| `exact mod id is not active: …` | the mod failed when the game started, or is not installed. Fix it and restart |
| `reload requires [runtime] hot_reload = true …` | the folder has no hot reload, or `--root` is wrong |

## When you must restart

Restart the game or server after:

- the mod failed at start: a reload cannot bring it up;
- a new or removed mod, or a changed `mtmod/runtime-index.json`;
- turning hot reload on or off, or an update of the host or UE4SS;
- a changed DLL. The reload says
  `restart required: native binary has no cooperative stateless sampler contract`.

The exception for a DLL is [`[native_reload]`](recipe.md#native_reload): your DLL keeps
no state, threads or pointers between calls, so the host can load a new copy beside the
old one. The game must already be running with that declaration; adding it needs one
restart. It does not suit a DLL that finds files by its own path, such as
[hello-native](../examples/hello-native/README.md). Windows may refuse to overwrite a DLL
the game has loaded; not tested.

A change of `version`, `[features]` or `[config]` in the recipe does not reach the game
folder by copying `Scripts/`. Edit `mtmod/config/<id>.json` (below), or bundle and copy
again.

## Settings

The host reads `mtmod/config/<id>.json` on every reload. A change does nothing until you
reload or restart.

**Folder set up by hand:** edit the file, then `mtmod reload`.

**Folder made by `mtpm`:** set the value in `motortown.toml`, then:

```toml
[dependencies.'rafal.production-export'.config.auto_repair]
threshold = 0.3
```

```sh
./mtpm install
mtmod reload rafal.production-export
```

`install` prints `Restart required: package files changed` here too. For a changed
setting of a running mod the reload is enough.

If you edit the JSON by hand in such a folder, `mtpm` then stops with
`refusing to overwrite modified setting "/config" …`. Keep a copy and put it back;
deleting the file does not help.

## Finish

**Folder made by `mtpm`.** `mtpm` refuses to overwrite the files you copied. Delete your
mod's folder, set `hot_reload = false` in `motortown.toml`, and install:

```sh
rm -r mtmod/mods/<id>
./mtpm install
```

This puts back the released files and removes `dev.lua`. `mtmod/data/` stays. Restart.

**Folder set up by hand.** Copy `$S/entrypoints/static.lua` over
`MTModHost/Scripts/main.lua`, delete `dev.lua` and `native-reload.lua` beside it, and
restart.

**Ship** your repository, not the game folder: raise `version` and
[publish](authors.md#publish). `dist/` and `package/` do not belong in Git. Players and
servers get hot reload only if they turn it on.

## What was checked

The commands ran on macOS against the installed host in a test process with stand-ins for
the UE4SS functions: the `mtpm` steps with a real `motortown-companion` test release in a
stand-in server folder, the by-hand steps with `hello-mod`, a reload in a client folder,
and `[native_reload]` with a stand-in DLL loader. Not run: the real game or server,
Windows, PowerShell, Wine.
