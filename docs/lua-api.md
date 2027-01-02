# Lua API

Every function and value the host gives your mod, each with a `main.lua` you can paste.

Mods run in UE4SS with Lua 5.4. One shared mod, the host, starts all others, each with
its own globals and modules. That keeps mods from overwriting each other. It is not a
sandbox: a mod can do anything the game process can.

The outputs below come from the repository's host run without the game, with stand-ins
for the UE4SS functions. In the game the lines are in `UE4SS.log`. `…` stands for the
server folder. The settings are those of the
[example mod](../examples/hello-mod/README.md).

- [Run an example](#run-an-example)
- [Timers](#timers)
- [Hooks](#hooks)
- [`mtmod_context`](#mtmod_context)
- [Loading code](#loading-code)
- [Game objects](#game-objects)
- [Errors](#errors)
- [Start and reload](#start-and-reload)
- [Functions that raise](#functions-that-raise)

## Run an example

Put it in `mod/Scripts/main.lua` of a copy of the example mod and run, in that copy:

```sh
uv run --with lupa python ../motortown-mod-federation/runtime/tests/run.py \
  --mod-dist mod --mod-recipe creator-release.toml
```

The test checks that the mod loads, reloads and unloads. It does not show what the mod
prints. It also fails a mod that keeps no timer or hook, so for an example without one,
add this line:

```lua
LoopInGameThreadWithDelay(1000, function() end)
```

The test has no `EngineTickAvailable`; for the frame examples, set it to `true` in the
first line. The example under [Errors](#errors) that leaves the mod inactive fails the
test, as it should.

`print` writes to `UE4SS.log`. End the text with `\n` and start it with your mod's name.

```lua
print("[hello-mod] Hello from Lua\n")
```

```text
[hello-mod] Hello from Lua
```

## Timers

All callbacks run on the game thread. Timers start when your main file has finished, and
stop on reload.

The first four functions return a handle, a number, for `CancelDelayedAction` only. The
host numbers its own handles, so do not pass one to other UE4SS functions such as
`PauseDelayedAction`.

### `LoopInGameThreadWithDelay(ms, fn)`

Runs `fn` every `ms` milliseconds.

```lua
LoopInGameThreadWithDelay(1000, function()
    print("[hello-mod] tick\n")
end)
```

```text
[hello-mod] tick
[hello-mod] tick
[hello-mod] tick
…
```

### `ExecuteInGameThreadWithDelay(ms, fn)`

Runs `fn` once, after `ms` milliseconds.

```lua
ExecuteInGameThreadWithDelay(5000, function()
    print("[hello-mod] five seconds later\n")
end)
```

```text
[hello-mod] five seconds later
```

### `LoopInGameThreadAfterFrames(n, fn)`

Runs `fn` every `n` frames. UE4SS can only count frames if `EngineTickAvailable` is true.

```lua
if EngineTickAvailable then
    LoopInGameThreadAfterFrames(30, function()
        print("[hello-mod] 30 more frames\n")
    end)
end
```

```text
[hello-mod] 30 more frames
[hello-mod] 30 more frames
[hello-mod] 30 more frames
…
```

### `ExecuteInGameThreadAfterFrames(n, fn)`

Runs `fn` once, after `n` frames.

```lua
if EngineTickAvailable then
    ExecuteInGameThreadAfterFrames(1, function()
        print("[hello-mod] next frame\n")
    end)
end
```

```text
[hello-mod] next frame
```

### `ExecuteInGameThread(fn)`

Runs `fn` once, as soon as possible after your main file has finished.

```lua
ExecuteInGameThread(function()
    print("[hello-mod] second\n")
end)
print("[hello-mod] first\n")
```

```text
[hello-mod] first
[hello-mod] second
```

### `CancelDelayedAction(handle)`

Stops a timer. To stop it from inside its own callback, declare `local handle` first.

```lua
local count = 0
local handle
handle = LoopInGameThreadWithDelay(1000, function()
    count = count + 1
    print("[hello-mod] run " .. count .. "\n")
    if count == 2 then CancelDelayedAction(handle) end
end)
```

```text
[hello-mod] run 1
[hello-mod] run 2
```

## Hooks

A hook runs your function when the game calls one of its own. Hooks are removed on
reload.

### `RegisterHook(path, before, after)`

`path` is `/Script/<module>.<class>:<function>`; find paths with the UE4SS
[dumpers](https://docs.ue4ss.com/feature-overview/dumpers.html). `after` is optional.
The arguments are what
[UE4SS passes](https://docs.ue4ss.com/lua-api/global-functions/registerhook.html): the
object, then the function's parameters, each read with `:get()`.

```lua
RegisterHook("/Script/MotorTown.MTCompanySystem:OnPlayerStateRemoved", function(system, player)
    print("[hello-mod] leaving: " .. player:get():GetFullName() .. "\n")
end)
```

Two players leave:

```text
[hello-mod] leaving: PlayerState_1
[hello-mod] leaving: PlayerState_1
```

The host registers the hook at once, so `pcall(RegisterHook, ...)` catches a refusal.
The callbacks stay silent until your main file has finished.

### `UnregisterHook(path, handle)`

Removes a hook early. `handle` is the first value `RegisterHook` returned.

```lua
local path = "/Script/MotorTown.MTCompanySystem:OnPlayerStateRemoved"
local handle
handle = RegisterHook(path, function()
    print("[hello-mod] first player left\n")
    UnregisterHook(path, handle)
end)
```

```text
[hello-mod] first player left
```

Two players left here too, and the line appears once.

## `mtmod_context`

A table that is ready before your first line runs. Paths use `/` and have no trailing
slash.

### `config`

The values of the recipe's [`[config]`](recipe.md#features-and-config) with the server owner's
changes. `mtpm` has already checked types and limits.

```lua
local config = mtmod_context.config
print("[hello-mod] " .. config.message .. ", every " .. config.interval_seconds .. " s\n")
```

```text
[hello-mod] Hello from Lua, every 60 s
```

### `features`

The switches of the recipe's [`[features]`](recipe.md#features-and-config), `true` or `false`.

```lua
print("[hello-mod] count_starts: " .. tostring(mtmod_context.features.count_starts) .. "\n")
```

```text
[hello-mod] count_starts: false
```

### `data_root`

The folder for files your mod saves. It survives updates and removal of the mod. `mtpm`
creates it. Lua cannot create folders, and the folder can be missing or read-only, so
check the result of `io.open`.

```lua
local path = mtmod_context.data_root .. "/score.txt"
local file = assert(io.open(path, "w"))
file:write(42)
file:close()

file = assert(io.open(path, "r"))
print("[hello-mod] saved score: " .. file:read("n") .. "\n")
file:close()
```

```text
[hello-mod] saved score: 42
```

### `mod_root`

The folder with your installed files. Read only: updates replace it. This needs a file
`mod/greeting.txt`.

```lua
local file = assert(io.open(mtmod_context.mod_root .. "/greeting.txt"))
print("[hello-mod] " .. file:read("l") .. "\n")
file:close()
```

```text
[hello-mod] Good evening
```

### `game_root`

The server folder, or the game folder on a client.

```lua
print("[hello-mod] game folder: " .. mtmod_context.game_root .. "\n")
```

```text
[hello-mod] game folder: …
```

### `target`

`"dedicated"` or `"client"`. Needs host 1.1.0: set
`mod_loader = ">=1.1.0 <2.0.0"`.

```lua
print("[hello-mod] running on: " .. mtmod_context.target .. "\n")
```

```text
[hello-mod] running on: dedicated
```

### `native_path`

The full path of the DLL in [`[entrypoints] native`](recipe.md#entrypoints), or `nil`
without one. Needs host 1.1.0.

```lua
print("[hello-mod] my DLL: " .. tostring(mtmod_context.native_path) .. "\n")
```

```text
[hello-mod] my DLL: nil
```

### `runtime_version`

The version of the host, not of your mod.

```lua
print("[hello-mod] host " .. mtmod_context.runtime_version .. "\n")
```

```text
[hello-mod] host 1.2.1
```

### `protocol`

The protocol version between `mtmod reload` and the host.

```lua
print("[hello-mod] reload protocol " .. mtmod_context.protocol .. "\n")
```

```text
[hello-mod] reload protocol 1
```

## Loading code

Module names for `require` have only letters, digits and `_`. File paths for `dofile`
and `loadfile` must be inside `mod_root`.

### `require(name)`

Loads `Scripts/<name>.lua` once and returns what it returns.

```lua
-- Scripts/greeting.lua
return { text = "Hello from a module" }
```

```lua
-- Scripts/main.lua
local greeting = require("greeting")
print("[hello-mod] " .. greeting.text .. "\n")
```

```text
[hello-mod] Hello from a module
```

### `dofile(path)`

Runs a file, every time you call it.

```lua
-- Scripts/prices.lua
return { fuel = 3 }
```

```lua
-- Scripts/main.lua
local prices = dofile(mtmod_context.mod_root .. "/Scripts/prices.lua")
print("[hello-mod] fuel costs " .. prices.fuel .. "\n")
```

```text
[hello-mod] fuel costs 3
```

### `loadfile(path)`

Returns the file as a function, without running it.

```lua
-- Scripts/prices.lua
return { fuel = 3 }
```

```lua
-- Scripts/main.lua
local chunk = assert(loadfile(mtmod_context.mod_root .. "/Scripts/prices.lua"))
print("[hello-mod] fuel costs " .. chunk().fuel .. "\n")
```

```text
[hello-mod] fuel costs 3
```

### `load(text)`

As in stock Lua, but the code sees your mod's globals.

```lua
greeting = "hello"
print("[hello-mod] " .. load("return greeting")() .. "\n")
```

```text
[hello-mod] hello
```

### `package.loadlib(path, symbol)`

Loads your mod's one DLL and returns its function `symbol`. Only
`mtmod_context.native_path` is accepted.

```lua
local add = assert(package.loadlib(mtmod_context.native_path, "add"))
ExecuteInGameThread(function()
    local sum, problem = add(40, 2)
    print("[hello-mod] " .. (sum or problem) .. "\n")
end)
```

```text
[hello-mod] 42
```

The DLL's side needs one file, [`mtmod.hpp`](../native/mtmod.hpp). Copy it next to your
source:

```cpp
#include "mtmod.hpp"

MTMOD_FUNCTION(add) {
    int64_t a = lua.integer(1), b = lua.integer(2);
    if (lua.failed()) return;
    lua.push(a + b);
}
```

A DLL function can:

- take strings, integers, numbers and booleans. For a table, pass its fields or a text;
- return up to 8 values with `lua.push`;
- report a problem: Lua gets `nil` and a message, such as
  `argument 1: expected an integer`, or your own from `lua.fail`;
- call a Lua function that it got as an argument, with up to 4 values:
  `if (lua.call(1, "text")) … lua.integer(lua.Result)`. If the function raises an error,
  Lua gets `nil` and that error.

Rules:

- Call it only from timers and hooks; during the main file it raises an error. The host
  activates a mod only after its whole main file has run, so a mod that fails to load has
  never run native code.
- Do not keep a Lua function in the DLL. Call it before your function returns.
- Do not touch Lua from a worker thread. Queue the results in the DLL and fetch them from
  a timer.
- Do not link your own copy of Lua: it does not share UE4SS's lock and
  [can freeze or crash the game](https://github.com/UE4SS-RE/RE-UE4SS/issues/1476).
- With a UE4SS other than 4.0.0 the header may not find what it needs. Lua then gets `nil`
  and a message, or no values at all.
- A DLL that keeps a thread, a socket, a hook or a game pointer between calls needs
  [`MTMOD_SHUTDOWN`](hot-reload.md#a-mod-with-a-dll), so that a hot reload can replace it.

[Hello Native](../examples/hello-native/README.md) is a complete mod,
[Hello Worker](../examples/hello-worker/README.md) one with a thread.

No DLL was called in the game yet. The header was tested in an x64 emulator that runs the
Lua code of the real `UE4SS.dll` 4.0.0 with stand-ins for Windows. That does not cover
several threads.

## Game objects

Other UE4SS functions, such as `FindFirstOf` and `StaticFindObject`, work as in the
[UE4SS documentation](https://docs.ue4ss.com/). The host does not undo what they
register. The game world does not exist yet when your main file runs, so look again.

```lua
local handle
handle = LoopInGameThreadWithDelay(1000, function()
    local state = FindFirstOf("MotorTownGameState")
    if state and state:IsValid() then
        print("[hello-mod] the world is ready\n")
        CancelDelayedAction(handle)
    end
end)
```

```text
[hello-mod] the world is ready
```

## Errors

An error in your main file makes the mod inactive, together with the mods that depend
on it. The others run.

```lua
assert(io.open(mtmod_context.data_root .. "/prices.txt"))
```

```text
[MTModHost] mod you.hello-mod is inactive: …/mtmod/mods/you.hello-mod/Scripts/main.lua:1: …/mtmod/data/you.hello-mod/prices.txt: No such file or directory
```

The host does not catch errors in timers and hooks. Use `pcall` and log the reason.

```lua
ExecuteInGameThreadWithDelay(1000, function()
    local ok, problem = pcall(error, "no price list", 0)
    if not ok then print("[hello-mod] " .. problem .. "\n") end
end)
```

```text
[hello-mod] no price list
```

`pcall` does not help against an endless loop or a crash in a DLL. Those take the whole
server down.

## Start and reload

The host runs your main file at server start, dependencies first. There is no unload
function for Lua, and a reload starts your Lua variables again. Save what must survive. A
DLL can have a [shutdown](hot-reload.md#a-mod-with-a-dll).

```lua
local path = mtmod_context.data_root .. "/count.txt"
local file = io.open(path, "r")
local count = file and file:read("n") or 0
if file then file:close() end

LoopInGameThreadWithDelay(1000, function()
    count = count + 1
    print("[hello-mod] count " .. count .. "\n")
    local out = io.open(path, "w")
    if out then
        out:write(count)
        out:close()
    end
end)
```

```text
[hello-mod] count 1
[hello-mod] count 2
[hello-mod] count 3
[hello-mod] count 4
…
```

The first three lines are before a reload, the fourth after it.

To reload while you work, set this in `motortown.toml`, install your folder with
`mtpm add --dev PATH` and restart the game or server once:

```toml
[runtime]
hot_reload = true
```

Then run `mtmod reload <mod-id>` after every change. It brings your changed files along. If the new code fails, the old code keeps running. [The whole loop](hot-reload.md)

## Functions that raise

The host cannot undo these on reload, so they raise `unsupported unowned API`.

```lua
local ok, problem = pcall(LoopAsync, 1000, function() end)
print("[hello-mod] " .. tostring(ok) .. ": " .. problem:match("unsupported.*") .. "\n")
```

```text
[hello-mod] false: unsupported unowned API: LoopAsync
```

| Function | Use instead |
| --- | --- |
| `LoopAsync` | `LoopInGameThreadWithDelay` |
| `ExecuteAsync` | `ExecuteInGameThread` |
| `ClearAllDelayedActions` | `CancelDelayedAction` for each timer |
| `NotifyOnNewObject`, `RegisterLoadMapPostHook`, `RegisterBeginPlayPostHook` | a timer that [looks for the object](#game-objects) |
| `RegisterKeyBind`, `RegisterConsoleCommandHandler` | nothing |
| `RestartMod`, `RestartCurrentMod` | `mtmod reload` |
| `UninstallMod`, `UninstallCurrentMod` | `mtpm remove` |
