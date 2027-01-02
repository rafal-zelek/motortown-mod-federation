# The Lua host

Internals of the shared runtime, for work on Federation itself. To write a mod, see the
[Lua API](../docs/lua-api.md).

- [Installed layout](#installed-layout)
- [Isolation and failures](#isolation-and-failures)
- [Hot reload](#hot-reload)
- [Native reload](#native-reload)
- [UE4SS settings](#ue4ss-settings)
- [Checks](#checks)

## Installed layout

`mtpm` installs the pinned official UE4SS 4.0.0 and the host (`lua/`, with one of
`entrypoints/`) as the UE4SS mod `MTModHost`. `lua/host.lua` declares the host version
(1.3.0) and the protocol (1); the Go code reads both from there. On a dedicated server
UE4SS starts through the [`version.dll` proxy](proxy/README.md).

`native/mtmod.dll` is installed beside `host.lua`. It gives the DLLs of mods the functions
of [`native/mtmod.h`](../native/mtmod.h) and is the only code that knows names and layouts
inside `UE4SS.dll`. The host loads it with the first DLL that exports `mtmod_init`. If
UE4SS lacks a name or keeps its Lua state elsewhere, the mod stays inactive and the message
names everything that is missing and the version found. After a change of `mtmod.c` or of
the pinned UE4SS, build it with the same compiler as the proxy; CI compares the bytes:

```sh
CC=/path/to/llvm-mingw/bin/x86_64-w64-mingw32-gcc runtime/native/build.sh
```

In the game folder:

| Path | Content |
| --- | --- |
| `mtmod/runtime-index.json` | `{"version":1,"target":"dedicated","mods":[…],"dependencies":{…}}`, mods in dependency order; no `target` means `dedicated` |
| `mtmod/mods/<id>/` | the mod and its `mtmod-runtime.json` |
| `mtmod/config/<id>.json` | effective features and config |
| `mtmod/data/<id>/` | the mod's own files |
| `mtmod/control/` | reload requests and replies |

The host finds the game folder from the location of its own `main.lua`. A missing or
invalid index stops it.

## Isolation and failures

Each mod gets its own `_G`, module cache and `require`. This separates cooperating mods.
It is not a sandbox.

A mod that fails to load or activate is logged once
(`[MTModHost] mod <id> is inactive: …`), its hooks and timers are released, and mods that
depend on it stay inactive. Others run. A mod whose target differs from the index stays
inactive. Lua errors only: a native crash or an endless loop affects the whole game.

`RegisterHook` registers at once, so `pcall` can handle a refusal; callbacks do nothing
until the mod is active. Timers and `ExecuteInGameThread` wait for activation.

## Hot reload

`[runtime] hot_reload` (default `false`) only changes the host: without it `dev.lua` and
`native-reload.lua` are not installed and requests are never read. The lock records the
setting.

`mtmod reload <id>` writes a request with a token and an expiry. The host polls on the
game thread, loads the new code with its timers held and hooks silent, and only then
swaps: old callbacks off, new ones registered, old ones removed. A failure keeps the old
code. A missing reply means unconfirmed, not rolled back.

## Native reload

With hot reload on, `native-reload.lua` copies the DLL to `<name>.mtmod-<number>.dll` in the
same folder for every load of the mod and loads that copy. The first load after a start of
the game deletes the copies of earlier runs; one that is still in use keeps its number.
`mtpm` refuses such a name in a package and ignores the files otherwise. Once the new code is registered, the host
calls `mtmod_shutdown` of the old copy, if it exports one, then drops its references to the
old functions and lets the new code run. `nil` with a message as the answer, or a Lua error,
refuses the reload and the old copy stays. Old copies are never unloaded. Do not delete
those files while the game runs. For authors:
[A mod with a DLL](../docs/hot-reload.md#a-mod-with-a-dll).

With and without hot reload, the host also calls `mtmod_shutdown` once when the game quits:
from `RegisterEndPlayPreHook`, for the reason `EEndPlayReason::Quit` (4). It registers that
hook only for a mod with a shutdown. UE4SS 4.0.0 itself stops no Lua mod when the process
ends.

## UE4SS settings

`mtpm` sets these keys of `UE4SS-settings.ini` to `0`: `EnableHotReloadSystem`,
`EnableAutoReloadingLuaMods`, `EnableDebugKeyBindings`, `ConsoleEnabled`,
`GuiConsoleEnabled`, `GuiConsoleVisible`. It installs no built-in UE4SS mods and refuses
while `CheatManagerEnablerMod`, `ConsoleCommandsMod`, `ConsoleEnablerMod` or `Keybinds`
is enabled. The reload code stays in UE4SS; the host only rejects the reload functions in
mod environments.

## Checks

Lua 5.4 through `lupa`, with stand-ins for UE4SS:

```sh
go test ./runtime ./cmd/mtmod
uv run --with lupa python runtime/tests/run.py
uv run --with lupa python runtime/tests/run.py \
  --mod-dist examples/hello-mod/mod --mod-recipe examples/hello-mod/creator-release.toml
```

They need a C++ compiler for the native fixture. The last command also loads, reloads and
unloads the given mod, with default and with all features, and requires at least one hook
or timer. None of this shows behaviour in the game or under Wine.

The DLL contract has its own test, for C++ and Rust. It needs Cargo too:

```sh
uv run --with lupa python runtime/tests/native/run.py
```

On Windows, `--ue4ss PATH/UE4SS.dll` runs it in the Lua of that file instead of `lupa`.
