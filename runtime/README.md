# Shared dedicated runtime

Internals of the Lua host, for people who work on Federation itself. To write a mod,
see the [Lua API reference](../docs/lua-api.md).

`Files(hotReload)` embeds the host files relative to the UE4SS directory.
The installer merges the `MTModHost : 1` registration and its owned settings,
installs the pinned official UE4SS release, and creates game-root
`mtmod/control` before first boot. Runtime version is 1.1.0,
management protocol major is 1; `lua/host.lua` declares both and the Go side
reads them from it. A missing or invalid index stops the host instead of
silently running no mods.

The index is `mtmod/runtime-index.json`,
`{ "version": 1, "target": "dedicated", "mods": ["id"] }`, in dependency order, with an optional `"dependencies": { "id": ["id"] }` naming
the runtime mods each one needs. Each mod has `mtmod/mods/id/mtmod-runtime.json` and one
`mtmod/config/id.json`. The host supplies an isolated `_G`, module cache and
`require`. Isolation separates cooperative mods' globals/module caches; it is
not a security sandbox for malicious trusted code.

### `mtmod_context`

| Field | Value |
| --- | --- |
| `features`, `config` | the mod's effective settings from `mtmod/config/id.json` |
| `mod_root` | `GAME_ROOT/mtmod/mods/id`, the installed package; replaced on update |
| `data_root` | `GAME_ROOT/mtmod/data/id`, the mod's own persistent files |
| `game_root` | the game root |
| `target` | `client` or `dedicated`, from the index; an index without it means `dedicated` |
| `native_path` | the DLL declared as `entrypoints.native`, or nil |
| `runtime_version` | version of this runtime contract, not of the mod package |
| `protocol` | management protocol major |

Paths use forward slashes without a trailing slash, as the game process sees
them (Wine-visible under Wine). The host derives `GAME_ROOT` from the location of
its own `main.lua`, so no path is configured.

`mtpm` creates `data_root`; the host does not, and plain Lua cannot create
directories, so only files directly inside it can be assumed to be writable.
The directory can be missing (an operator deleted it) or not writable by the
server account. The mod still starts and should treat every IO error there as
non-fatal.

A mod whose descriptor does not name the target of the installation stays inactive.

### Failure isolation

A mod that raises while loading or while its registrations are activated is
logged once (`[MTModHost] mod ID is inactive: ...` in `UE4SS.log`), left
inactive, and its hooks and timers are released. Mods that depend on it stay
inactive too. All other mods run. This covers Lua errors only: a crash inside a
native library or an endless loop still affects the whole server, and a loaded
library is not unloaded.

`RegisterHook` registers immediately, also at load, so a refusal raises inside
the mod's call and `pcall` handles it. The callbacks do nothing until the mod is
active. Timers and `ExecuteInGameThread` requested at load are held until
activation; a refusal there fails the mod's activation. Once the mod is active,
every registration raises inside the call.

With `hot_reload = true`, the host polls local operator requests on the game thread.
A candidate's timers are held and its hooks stay silent until startup succeeds.
Activation disables the
old owner, registers the new owner, then cancels/unregisters old callbacks.
Registration failure disables/cancels the partial candidate and restores the
prior active owner. Unsupported registration APIs fail explicitly. The current
host wraps `RegisterHook`, `UnregisterHook`, the ordinary two-argument delayed
and frame timer APIs, cancellation, and one-shot `ExecuteInGameThread`.
Version 1 does not expose every UE4SS callback/overload as an owned API.

`mtmod reload ID --root GAME_ROOT` requires `[runtime] hot_reload = true`. It uses an
OS lock, expiring requests, protocol-major checks and exact token/id replies.
Malformed, expired and mismatched requests cannot select a different mod.
Acknowledgement timeout is an unconfirmed outcome, not proof of rollback.

Native updates default to restart required. Native activation on reload, only
with hot reload on, requires a descriptor `native_reload` object declaring
`contract="stateless-sampler-v1"` and the exported C identifier in `symbol`.
The author promises synchronous stateless sampling: no workers, retained
pointers, callbacks, mutable persistent state or unfinished operations after
return. The host checks the declared export, stages bytes at a distinct native
generation path, and switches callbacks only at the ownership boundary. It
never invokes the export during validation and never unloads previous DLLs.
A missing export preserves the old owner. General native initialization and
stateful plugins are outside this contract. Loaded generations remain on disk
and in process until a planned restart; do not delete live generation files.

## The `hot_reload` setting

`[runtime] hot_reload` in the operator profile defaults to `false`. Both values
install the same hash-pinned official UE4SS 4.0.0 files and the same UE4SS
settings. They differ only in the host: with `false`, `dev.lua`,
`native-reload.lua` and the request poller are not installed, so reload requests
are never read. After changing the value, run `mtpm install` without `--locked`
and restart the server. The lock records it as `runtime.hot_reload`.

The installer owns these keys in `UE4SS-settings.ini`, all set to `0`:
`[General]` `EnableHotReloadSystem`, `EnableAutoReloadingLuaMods` and
`EnableDebugKeyBindings`; `[Debug]` `ConsoleEnabled`, `GuiConsoleEnabled` and
`GuiConsoleVisible`. No UE4SS built-in mod is installed, and an install is
refused while `CheatManagerEnablerMod`, `ConsoleCommandsMod`,
`ConsoleEnablerMod` or `Keybinds` is enabled in `mods.txt` or by `enabled.txt`.
`BPModLoaderMod` may stay enabled for Blueprint mods; its INS key reloads them.

**Reload is disabled by configuration. The reload code remains in the official
DLL**, including the Lua `RestartMod`, `RestartCurrentMod` and `UninstallMod`
functions. The host rejects those calls from a mod's environment, but this is not
a sandbox: mods are trusted code with the server's full privileges. Settings the
installer does not own, such as `[Overrides]` mod paths, stay under operator
control.

Upstream API evidence, opened and checked against the pinned source/release:

- https://docs.ue4ss.com/release/lua-api/global-functions/modmanagement.html
- https://docs.ue4ss.com/lua-api/global-functions/delayedactions.html
- https://docs.ue4ss.com/dev/lua-api/global-functions/unregisterhook.html
- https://raw.githubusercontent.com/UE4SS-RE/RE-UE4SS/30afe5fff94a94c2313e220b2002059a080da9a0/UE4SS/src/Mod/LuaMod.cpp

Offline checks (Lua 5.4 via `lupa`, ordinary native shared libraries):

```sh
go test ./runtime ./cmd/mtmod
uv run --with lupa python runtime/tests/run.py
# also smoke-test a mod; CI does this with the example
uv run --with lupa python runtime/tests/run.py \
  --mod-dist examples/hello-mod/mod --mod-recipe examples/hello-mod/creator-release.toml
```

The native fixture loads two harmless actual shared libraries and checks a
missing-export rollback twice. The other fixtures are built-in neutral mods with
UE4SS API test doubles: separate require caches, staged ownership, rollback,
malformed and mismatched requests, native refusal without opt-in and per-mod
failure isolation. The smoke test loads, activates, reloads and unloads the given
payload with its recipe defaults and again with every feature on, in an empty
game world, and requires at least one hook or timer. These checks do not
establish in-game UE4SS/Wine execution or billing.
