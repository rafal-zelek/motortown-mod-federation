# Shared dedicated runtime

`Files(hotReload)` embeds the host files relative to the UE4SS directory.
The installer merges the `MTModHost : 1` registration and its owned settings,
installs the pinned official UE4SS release, and creates game-root
`mtmod/control` before first boot. Runtime version is 1.0.0,
management protocol major is 1. Index and effective JSON are authoritative;
missing/invalid input fails startup instead of silently running no mods.

The index is `mtmod/runtime-index.json`, `{ "version": 1, "mods": ["id"] }`,
in dependency order. Each mod has `mtmod/mods/id/mtmod-runtime.json` and one
`mtmod/config/id.json`. The host supplies an isolated `_G`, module cache and
`require`, with `mtmod_context.features`, `.config`, `.mod_root`, `.game_root`,
`.runtime_root`, `.version`, `.protocol`. Paths supplied to Lua are Wine-visible;
this dedicated deployment uses `Z:/runtime` for telemetry/checkpoint data.
Isolation separates cooperative mods' globals/module caches; it is not a
security sandbox for malicious trusted code.

With `hot_reload = true`, the host polls local operator requests on the game thread.
Candidate hooks/timers are held until startup succeeds. Activation disables the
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
uv run --with lupa python runtime/tests/run.py --companion-dist PATH_TO_BUILT_PAYLOAD
```

The native fixture loads two harmless actual shared libraries and checks a
missing-export rollback twice. The Companion fixture executes its actual built
Lua payload with UE4SS API test doubles; it checks separate require caches,
callback staging/release, partial-registration rollback, malformed/protocol
requests and native refusal without opt-in. These checks do not establish
in-game UE4SS/Wine execution or billing.
