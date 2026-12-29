# Lua API reference

What your Lua code can use, when it runs and what happens when it fails.

- [`mtmod_context`](#mtmod_context)
- [Timers and hooks](#timers-and-hooks)
- [Modules and globals](#modules-and-globals)
- [Start, reload, stop](#start-reload-stop)
- [Saving files](#saving-files)
- [Errors](#errors)
- [Reload while you develop](#reload-while-you-develop)
- [Native libraries](#native-libraries)

Mods run in UE4SS 4.0.0 with Lua 5.4. One shared mod, the host, starts all others.

## `mtmod_context`

A global table, ready before your first line runs.

| Field | Example | Meaning |
| --- | --- | --- |
| `config` | `config.interval_seconds` | settings from the recipe, with the owner's changes |
| `features` | `features.count_starts` | on/off switches, `true` or `false` |
| `data_root` | `<server>/mtmod/data/you.hello-mod` | folder for files your mod saves |
| `mod_root` | `<server>/mtmod/mods/you.hello-mod` | your installed files; replaced on update |
| `game_root` | `<server>` | the server folder |
| `runtime_version` | `"1.0.0"` | version of the host, not of your mod |
| `protocol` | `1` | version of the reload protocol |

Paths use `/` and do not end with one.

## Timers and hooks

The host tracks these and cancels them for you on reload.

| Function | Runs the callback |
| --- | --- |
| `LoopInGameThreadWithDelay(ms, fn)` | every `ms` milliseconds |
| `ExecuteInGameThreadWithDelay(ms, fn)` | once, after `ms` milliseconds |
| `LoopInGameThreadAfterFrames(n, fn)` | every `n` frames |
| `ExecuteInGameThreadAfterFrames(n, fn)` | once, after `n` frames |
| `ExecuteInGameThread(fn)` | once, as soon as possible |
| `CancelDelayedAction(handle)` | cancels one of the four timers above |
| `RegisterHook(path, before, after)` | when the game calls a function; `after` is optional |
| `UnregisterHook(path, handle)` | removes a hook |

Timers and `RegisterHook` return a handle. A hook can fail if the game does not
have that function, so catch it:

```lua
local ok, problem = pcall(RegisterHook, "/Script/SomeModule.SomeClass:SomeFunction", function(self)
    print("[hello-mod] called\n")
end)
if not ok then
    print("[hello-mod] no hook: " .. tostring(problem) .. "\n")
end
```

These UE4SS functions raise `unsupported unowned API` because the host cannot
undo them: `LoopAsync`, `ExecuteAsync`, `RegisterKeyBind`,
`RegisterConsoleCommandHandler`, `RegisterLoadMapPostHook`,
`RegisterBeginPlayPostHook`, `NotifyOnNewObject`, `RestartMod`,
`RestartCurrentMod`, `UninstallMod`, `UninstallCurrentMod`,
`ClearAllDelayedActions`.

All other UE4SS functions, such as `FindFirstOf` and `StaticFindObject`, work as
in the [UE4SS documentation](https://docs.ue4ss.com/). The host does not undo
what they register.

## Modules and globals

- `require("counter")` loads `Scripts/counter.lua` from your mod. Names have only
  letters, digits and `_`: no subfolders, no dots.
- `loadfile` and `dofile` need a full path inside `mod_root`.
- Each mod has its own globals and its own loaded modules. Two mods cannot
  overwrite each other's.
- `print` writes to `UE4SS.log`. End each message with `"\n"`.

This keeps mods out of each other's way. It is not a sandbox: a mod can read and
write any file the server can.

## Start, reload, stop

1. The host runs your main Lua file once when the server starts. Mods it depends
   on start first.
2. Hooks are registered at once, but stay silent until the file has finished.
3. Timers begin after the file has finished.

On reload the new code is loaded while the old code still runs. If it loads, the
host switches over and cancels the old timers and hooks. If it fails, the old code
keeps running.

There is no "unload" callback. Close files after each use, and save what you need
as you go. Lua variables do not survive a reload.

## Saving files

Write only to `data_root`. `mtpm` creates it and never deletes or changes what is
in it, not even when the mod is removed.

- Plain Lua cannot create folders, so put files directly in `data_root`.
- The folder can be missing or read-only. Check the result of `io.open` and carry
  on without the file.

[`counter.lua`](../examples/hello-mod/mod/Scripts/counter.lua) in the example does
this.

## Errors

An error while your mod starts stops only your mod, and the mods that depend on
it. `UE4SS.log` then has one line:

```text
[MTModHost] mod you.hello-mod is inactive: <the error>
```

The host does not catch errors inside timer and hook callbacks. Use `pcall` there
for anything that can fail.

An endless loop, or a crash in a DLL, still takes the whole server down.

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

Use `--root PATH` from another folder and `--timeout 30s` for a slow server. If the
new code fails, you get the error and the old code keeps running.

Copy your edits back to your repository. `mtpm` refuses to update a mod whose
files were edited. To undo your edits, delete the edited files and run
`mtpm install`.

## Native libraries

A mod can ship one DLL. Name it in the recipe, then load it from Lua:

```lua
local sample = assert(package.loadlib(
    mtmod_context.mod_root .. "/native/sample.dll", "exported_function"))
```

- The path must be the one in `[entrypoints] native`.
- Call the function only from timers and hooks, not while the main file loads.
- A changed DLL needs a server restart, except with
  [`[native_reload]`](recipe.md#native_reload).
