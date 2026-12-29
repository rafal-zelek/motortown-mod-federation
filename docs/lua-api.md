# Lua API reference

Every function and value your mod can use, each with an example you can paste into
`Scripts/main.lua`. The block below an example is what appears in `UE4SS.log`.

- [Log a message](#log-a-message)
- [Timers](#timers)
- [Hooks](#hooks)
- [`mtmod_context`](#mtmod_context): settings, folders, versions
- [Save and read files](#save-and-read-files)
- [Several Lua files](#several-lua-files)
- [Find a game object](#find-a-game-object)
- [Errors](#errors)
- [Start and reload](#start-and-reload)
- [Reload while you develop](#reload-while-you-develop)
- [Functions you cannot use](#functions-you-cannot-use)
- [Native libraries](#native-libraries)

Mods run in UE4SS 4.0.0 with Lua 5.4. One shared mod, the host, starts all others.
The examples use the settings of the [example mod](../examples/hello-mod/README.md).
Lines in round brackets, such as `(reload)`, are not in the log. They show when
something happens.

## Log a message

`print` writes to `UE4SS.log`. End each message with `\n`, and start it with the
name of your mod so you can find it.

```lua
print("[hello-mod] Hello from Lua\n")
```

```text
[hello-mod] Hello from Lua
```

## Timers

| Function | Runs your function |
| --- | --- |
| [`LoopInGameThreadWithDelay(ms, fn)`](#loopingamethreadwithdelay) | every `ms` milliseconds |
| [`ExecuteInGameThreadWithDelay(ms, fn)`](#executeingamethreadwithdelay) | once, after `ms` milliseconds |
| [`LoopInGameThreadAfterFrames(n, fn)`](#loopingamethreadafterframes) | every `n` frames |
| [`ExecuteInGameThreadAfterFrames(n, fn)`](#executeingamethreadafterframes) | once, after `n` frames |
| [`ExecuteInGameThread(fn)`](#executeingamethread) | once, as soon as possible |
| [`CancelDelayedAction(handle)`](#canceldelayedaction) | never again: stops a timer |

- Each of the first four returns a handle, a number. Use it only with
  `CancelDelayedAction`. Other UE4SS functions that take a handle, such as
  `PauseDelayedAction`, would act on a different timer.
- `ms` and `n` must be whole numbers. `0.5 * 1000` is not one;
  `math.floor(0.5 * 1000)` is.
- Timers stop by themselves on reload.

### `LoopInGameThreadWithDelay`

For work that repeats: announcements, checks, saving. The first run is after the
first delay, not at once.

```lua
local handle = LoopInGameThreadWithDelay(1000, function()
    print("[hello-mod] one more second\n")
end)
print("[hello-mod] timer " .. handle .. " started\n")
```

```text
[hello-mod] timer 1 started
[hello-mod] one more second
[hello-mod] one more second
...
```

To stop it, see [`CancelDelayedAction`](#canceldelayedaction).

### `ExecuteInGameThreadWithDelay`

For work that must wait a little, once.

```lua
local handle = ExecuteInGameThreadWithDelay(5000, function()
    print("[hello-mod] five seconds later\n")
end)
print("[hello-mod] timer " .. handle .. " started\n")
```

```text
[hello-mod] timer 1 started
[hello-mod] five seconds later
```

`CancelDelayedAction(handle)` stops it before it has run.

### `LoopInGameThreadAfterFrames`

For work that follows the server's frames, not the clock. Check
`EngineTickAvailable` first: without it, UE4SS cannot count frames and your mod
would not start.

```lua
if EngineTickAvailable then
    local handle = LoopInGameThreadAfterFrames(30, function()
        print("[hello-mod] 30 more frames\n")
    end)
    print("[hello-mod] timer " .. handle .. " started\n")
end
```

```text
[hello-mod] timer 1 started
[hello-mod] 30 more frames
[hello-mod] 30 more frames
...
```

To stop it, call `CancelDelayedAction(handle)`.

### `ExecuteInGameThreadAfterFrames`

For work that must wait until the game has finished what it is doing now, usually
one frame.

```lua
if EngineTickAvailable then
    local handle = ExecuteInGameThreadAfterFrames(1, function()
        print("[hello-mod] next frame\n")
    end)
    print("[hello-mod] timer " .. handle .. " started\n")
end
```

```text
[hello-mod] timer 1 started
[hello-mod] next frame
```

`CancelDelayedAction(handle)` stops it before it has run.

### `ExecuteInGameThread`

For work that should run as soon as your main file has finished.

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

You cannot stop it once the mod has started. If you may need to, use
`ExecuteInGameThreadWithDelay(1, fn)`.

### `CancelDelayedAction`

Stops one of the four timers that return a handle. To stop a timer from inside its
own function, write `local handle` on a line of its own first.

```lua
local count = 0
local handle
handle = LoopInGameThreadWithDelay(1000, function()
    count = count + 1
    print("[hello-mod] run " .. count .. "\n")
    if count == 3 then CancelDelayedAction(handle) end
end)
```

```text
[hello-mod] run 1
[hello-mod] run 2
[hello-mod] run 3
```

It returns nothing. Stopping a timer twice does no harm.

## Hooks

A hook runs your function each time the game calls one of its own functions.

| Function | What it does |
| --- | --- |
| [`RegisterHook(path, before, after)`](#registerhook) | starts a hook |
| [`UnregisterHook(path, handle)`](#unregisterhook) | stops it |

Hooks stop by themselves on reload.

### `RegisterHook`

For reacting to something in the game. This one runs when the game removes a player
who left.

```lua
local path = "/Script/MotorTown.MTCompanySystem:OnPlayerStateRemoved"

RegisterHook(path, function(system, player)
    print("[hello-mod] leaving: " .. player:get():GetFullName() .. "\n")
end, function(system, player)
    print("[hello-mod] the game is done\n")
end)
```

```text
(a player leaves)
[hello-mod] leaving: <name of the player object>
[hello-mod] the game is done
```

- `path` is `/Script/<module>.<class>:<function>`. To find paths, use UE4SS's
  [dumpers](https://docs.ue4ss.com/feature-overview/dumpers.html) on a copy of the game.
- `before` runs before the game's function, `after` runs after it. `after` is
  optional.
- Both get the object that the function was called on, then the function's own
  parameters. If the function returns something, `after` gets that value second,
  before the parameters.
- Each of them is wrapped. Call `:get()` to read it.
- If the path does not start with `/Script/`, `before` runs after the game's
  function, and `after` is never called.
- `RegisterHook` raises an error if the game has no such function.
  [Handle it](#a-hook-the-game-refuses).

### `UnregisterHook`

For a hook that you need only for a while. This one stops after the first player.

```lua
local path = "/Script/MotorTown.MTCompanySystem:OnPlayerStateRemoved"
local handle
handle = RegisterHook(path, function()
    print("[hello-mod] first player left\n")
    UnregisterHook(path, handle)
end)
```

```text
(a player leaves)
[hello-mod] first player left
(a player leaves)
```

## `mtmod_context`

A table that is ready before your first line runs.

| Field | What it is |
| --- | --- |
| [`config`](#config) | settings, with the server owner's changes |
| [`features`](#features) | on/off switches |
| [`data_root`](#data_root) | folder for files your mod saves |
| [`mod_root`](#mod_root) | folder with your installed files |
| [`game_root`](#game_root) | the server folder, or the game folder on a client |
| [`target`](#target) | `"dedicated"` or `"client"` |
| [`native_path`](#native_path) | your DLL, if you declared one |
| [`runtime_version`](#runtime_version) | version of the host |
| [`protocol`](#protocol) | version of the reload protocol |

Folders use `/` and do not end with one.

### `config`

The settings from `[config]` in your [recipe](recipe.md#config). `mtpm` has already
checked their types and limits.

```lua
local config = mtmod_context.config
print("[hello-mod] " .. config.message .. ", every " .. config.interval_seconds .. " s\n")
```

```text
[hello-mod] Hello from Lua, every 60 s
```

### `features`

The switches from `[features]` in your [recipe](recipe.md#features), `true` or
`false`.

```lua
if mtmod_context.features.count_starts then
    print("[hello-mod] counting starts\n")
else
    print("[hello-mod] count_starts is off\n")
end
```

```text
[hello-mod] count_starts is off
```

### `data_root`

The only folder your mod should write to. It survives updates, and even removing
the mod. [How to use it](#save-and-read-files)

```lua
print("[hello-mod] my data: " .. mtmod_context.data_root .. "\n")
```

```text
[hello-mod] my data: /server/mtmod/data/you.hello-mod
```

### `mod_root`

For reading files that you ship with the mod. Do not write here: updates replace
everything. This example has a file `mod/greeting.txt` with the text
`Good evening`.

```lua
local file = assert(io.open(mtmod_context.mod_root .. "/greeting.txt"))
print("[hello-mod] " .. file:read("l") .. "\n")
file:close()
```

```text
[hello-mod] Good evening
```

### `game_root`

The server folder, for reading the server's own files.

```lua
local file = io.open(mtmod_context.game_root .. "/DedicatedServerConfig.json")
if file then
    print("[hello-mod] found the server config\n")
    file:close()
end
```

```text
[hello-mod] found the server config
```

### `target`

Where the mod runs: `"dedicated"` on a server, `"client"` in a player's game. Useful
for a mod with [both targets](recipe.md#target). Needs host 1.1.0: set
`mod_loader = ">=1.1.0 <2.0.0"`.

```lua
print("[hello-mod] running on: " .. mtmod_context.target .. "\n")
```

```text
[hello-mod] running on: dedicated
```

### `native_path`

Full path of the DLL from `[entrypoints] native`, or `nil` without one. Needs host
1.1.0, like `target`. See [Native libraries](#native-libraries).

```lua
print("[hello-mod] my DLL: " .. tostring(mtmod_context.native_path) .. "\n")
```

```text
[hello-mod] my DLL: /server/mtmod/mods/you.hello-mod/native/sample.dll
```

### `runtime_version`

The version of the host, not of your mod. Useful in bug reports.

```lua
print("[hello-mod] host " .. mtmod_context.runtime_version .. "\n")
```

```text
[hello-mod] host 1.1.0
```

### `protocol`

The version of the messages between `mtmod reload` and the host. You normally do
not need it.

```lua
print("[hello-mod] reload protocol " .. mtmod_context.protocol .. "\n")
```

```text
[hello-mod] reload protocol 1
```

## Save and read files

Use normal Lua files in `data_root`. This saves a number and reads it back.

```lua
local path = mtmod_context.data_root .. "/score.txt"

local file, problem = io.open(path, "w")
if not file then
    print("[hello-mod] cannot save: " .. problem .. "\n")
    return
end
file:write(42)
file:close()

file = assert(io.open(path, "r"))
print("[hello-mod] saved score: " .. file:read("n") .. "\n")
file:close()
```

```text
[hello-mod] saved score: 42
```

- Check the result of `io.open`. The folder can be missing or read-only, and your
  mod should still run.
- Put files directly in `data_root`. Lua cannot create folders.

## Several Lua files

### `require`

Loads another file from your `Scripts/` folder and gives you what it returns. The
name has only letters, digits and `_`: no folders, no dots.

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

The file runs once. The next `require("greeting")` returns the same table.

### `dofile`

Runs a file every time you call it. It needs the full path, inside `mod_root`.
`loadfile` takes the same path and returns a function instead of running the file.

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

Each mod has its own global variables and modules, so two mods cannot overwrite
each other's. It is not a sandbox: a mod can read and write any file the server can.

## Find a game object

All other UE4SS functions, such as `FindFirstOf` and `StaticFindObject`, work as in
the [UE4SS documentation](https://docs.ue4ss.com/). The game world does not exist
yet when your main file runs, so look again until you find it.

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

The host does not undo what such functions register when your mod reloads.

## Errors

### An error at the start

It stops only your mod, and the mods that depend on it. The log says why.

```lua
local prices = assert(io.open(mtmod_context.data_root .. "/prices.txt"))
```

```text
[MTModHost] mod you.hello-mod is inactive: /server/mtmod/mods/you.hello-mod/Scripts/main.lua:1: /server/mtmod/data/you.hello-mod/prices.txt: No such file or directory
```

### An error in a timer or hook

The host does not catch these. Use `pcall` around anything that can fail, and log
the reason.

```lua
ExecuteInGameThreadWithDelay(1000, function()
    local ok, problem = pcall(function()
        error("no price list")
    end)
    if not ok then print("[hello-mod] " .. problem .. "\n") end
end)
```

```text
[hello-mod] /server/mtmod/mods/you.hello-mod/Scripts/main.lua:3: no price list
```

### A hook the game refuses

A game update can remove a function. With `pcall`, the rest of your mod still runs.

```lua
local ok, problem = pcall(RegisterHook, "/Script/MotorTown.NoSuchClass:NoSuchFunction", function()
    print("[hello-mod] called\n")
end)
if not ok then print("[hello-mod] no hook: " .. problem .. "\n") end
print("[hello-mod] still running\n")
```

```text
[hello-mod] no hook: Tried to register a hook with Lua function 'RegisterHook' but no UFunction with the specified name was found.
Function Name: /Script/MotorTown.NoSuchClass:NoSuchFunction
[hello-mod] still running
```

`pcall` does not help against an endless loop or a crash in a DLL. Those take the
whole server down.

## Start and reload

1. The host runs your main file once, when the server starts. Mods it depends on
   start first.
2. Hooks are registered at once, but stay silent until the file has finished.
3. Timers begin when the file has finished.

On [reload](#reload-while-you-develop) the new code is loaded first. If it loads,
the old timers and hooks stop. If it fails, the old code keeps running.

### What a reload forgets

Lua variables start again from the beginning. The old timer is gone, so there is
only one.

```lua
local count = 0
LoopInGameThreadWithDelay(1000, function()
    count = count + 1
    print("[hello-mod] count " .. count .. "\n")
end)
```

```text
[hello-mod] count 1
[hello-mod] count 2
(reload)
[hello-mod] count 1
...
```

### Keep a value over a reload

There is no "unload" function, so save the value whenever it changes. This also
keeps it over a server restart.

```lua
local path = mtmod_context.data_root .. "/count.txt"
local file = io.open(path, "r")
local count = file and file:read("n") or 0
if file then file:close() end

LoopInGameThreadWithDelay(1000, function()
    count = count + 1
    print("[hello-mod] count " .. count .. "\n")
    local out = io.open(path, "w")
    if out then out:write(count) out:close() end
end)
```

```text
[hello-mod] count 1
[hello-mod] count 2
(reload)
[hello-mod] count 3
...
```

## Reload while you develop

On a test server, you can change code without a restart. Turn it on in
`motortown.toml`, run `mtpm install` and restart the server once:

```toml
[runtime]
hot_reload = true
```

Then edit the files in `mtmod/mods/you.hello-mod/Scripts/` and run, from the
server folder:

```sh
mtmod reload you.hello-mod
```

```text
you.hello-mod reloaded
```

If the new code fails, you get `runtime refused reload:` and the error. Use
`--root PATH` from another folder and `--timeout 30s` for a slow server.

Copy your edits back to your repository. `mtpm` refuses to update a mod whose
files were edited. To undo your edits, delete the edited files and run
`mtpm install`.

## Functions you cannot use

The host cannot undo these, so they raise `unsupported unowned API`.

| Function | Use instead |
| --- | --- |
| `LoopAsync` | [`LoopInGameThreadWithDelay`](#loopingamethreadwithdelay) |
| `ExecuteAsync` | [`ExecuteInGameThread`](#executeingamethread) |
| `ClearAllDelayedActions` | [`CancelDelayedAction`](#canceldelayedaction) for each timer |
| `NotifyOnNewObject` | a timer that [looks for the object](#find-a-game-object) |
| `RegisterLoadMapPostHook` | a timer that [looks for the object](#find-a-game-object) |
| `RegisterBeginPlayPostHook` | a timer that [looks for the object](#find-a-game-object) |
| `RegisterKeyBind` | nothing: a server has no keyboard, and the client is not supported either |
| `RegisterConsoleCommandHandler` | nothing: the consoles are off |
| `RestartMod` | [`mtmod reload`](#reload-while-you-develop) |
| `RestartCurrentMod` | [`mtmod reload`](#reload-while-you-develop) |
| `UninstallMod` | `mtpm remove` |
| `UninstallCurrentMod` | `mtpm remove` |

## Native libraries

A mod can ship one DLL. Name it in `[entrypoints] native` in the
[recipe](recipe.md#entrypoints), then load it by that path. The DLL in this example
writes one line each time it is called.

```lua
local sample = assert(package.loadlib(mtmod_context.native_path, "exported_function"))
LoopInGameThreadWithDelay(1000, sample)
```

```text
[sample.dll] called
[sample.dll] called
...
```

- Call the function only from timers and hooks, not while the main file loads.
- No other file can be loaded as a DLL.
- A changed DLL needs a server restart, except with
  [`[native_reload]`](recipe.md#native_reload).
