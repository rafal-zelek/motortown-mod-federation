# Shared dedicated runtime

`Files("dev"|"prod")` embeds the host files relative to the UE4SS directory.
The installer merges the `MTModHost : 1` registration and its owned settings,
installs the pinned official UE4SS release, and creates game-root
`mtmod/control` before first development boot. Runtime version is 1.0.0,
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

Development management polls local operator requests on the game thread.
Candidate hooks/timers are held until startup succeeds. Activation disables the
old owner, registers the new owner, then cancels/unregisters old callbacks.
Registration failure disables/cancels the partial candidate and restores the
prior active owner. Unsupported registration APIs fail explicitly. The current
host wraps `RegisterHook`, `UnregisterHook`, the ordinary two-argument delayed
and frame timer APIs, cancellation, and one-shot `ExecuteInGameThread`.
Version 1 does not expose every UE4SS callback/overload as an owned API.

`mtmod reload ID --root GAME_ROOT` requires the development profile. It uses an
OS lock, expiring requests, protocol-major checks and exact token/id replies.
Malformed, expired and mismatched requests cannot select a different mod.
Acknowledgement timeout is an unconfirmed outcome, not proof of rollback.

Native updates default to restart required. Development-only native activation
requires a descriptor `native_reload` object declaring
`contract="stateless-sampler-v1"` and the exported C identifier in `symbol`.
The author promises synchronous stateless sampling: no workers, retained
pointers, callbacks, mutable persistent state or unfinished operations after
return. The host checks the declared export, stages bytes at a distinct native
generation path, and switches callbacks only at the ownership boundary. It
never invokes the export during validation and never unloads previous DLLs.
A missing export preserves the old owner. General native initialization and
stateful plugins are outside this contract. Loaded generations remain on disk
and in process until a planned restart; do not delete live generation files.

Production excludes `dev.lua`, `native-dev.lua` and the management poller.
**The stock UE4SS v4.0.0 DLL itself still contains restart/uninstall and GUI
reload APIs.** Disabling hot-reload settings does not remove that implementation.
This host separation alone does not satisfy a requirement for a reload-free
production binary. A separately built/verified upstream runtime artifact is
required; release must not claim that property from this package.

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
in-game UE4SS/Wine execution, billing, or a production reload-free binary.
