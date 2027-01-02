# Native mods in other languages

A mod's DLL talks to Lua through a few plain C functions, so it can be written in any
language that makes a Windows x64 DLL. To write one in C++ start with
[Hello Native](../examples/hello-native/README.md), in Rust with
[Hello Rust SQLite](../examples/hello-rust-sqlite/README.md).

UE4SS exports no Lua functions, only members of a C++ class. Federation's own small DLL,
`mtmod.dll`, is the one place that knows them. It is installed with the host and pinned to
the same UE4SS. When UE4SS changes, Federation brings a new `mtmod.dll`, and your DLL stays
as it is. Do not link your own copy of Lua: it does not share UE4SS's lock and
[can freeze or crash the game](https://github.com/UE4SS-RE/RE-UE4SS/issues/1476).

## What your DLL exports

| Export | When it is called |
| --- | --- |
| `const char *mtmod_init(const mtmod_api *api)` | once, when Lua loads the first function. Keep `api` and return `NULL`, or return a text that says why not |
| `int NAME(void *lua)` | when Lua calls the function. Pass `lua` to `api->run` and return its result |
| `int mtmod_shutdown(void *lua)` | optional, built like any other function: [stop and release everything](hot-reload.md#a-mod-with-a-dll) |

## What you get

[`mtmod.h`](../native/mtmod.h) is the whole contract. `mtmod_api` is a struct with:

| Field | Use |
| --- | --- |
| `contract` | the version, now 1. In `mtmod_init`, refuse a smaller number than you were built for |
| `run(lua, body, data)` | calls your `body(call, data)`. The other functions work only inside it |
| `count(call)` | how many arguments Lua passed |
| `get(call, index, kind, &value)` | reads argument 1, 2, …, or with 0 the result of `call`. Returns 0 if it has another kind |
| `push(call, &value)` | adds a return value, at most 8 |
| `call(call, function, values, count)` | calls a Lua function that you got as an argument |
| `fail(call, text, size)` | Lua gets `nil` and your text. The first one counts |
| `failed(call)` | whether that happened |
| `mod_root`, `data_root` | the folders of [`mtmod_context`](lua-api.md#mod_root), as text |

A value is a `kind` with a text, an integer, a number or a boolean. Later versions only add
fields at the end, so an old DLL works with a new Federation.

Take folders from there, not from the path of your DLL: with hot reload on it runs from
[a copy](hot-reload.md#a-mod-with-a-dll).

Logging stays in Lua: `print` what your function returns.

## The wrappers

| | Files | Use |
| --- | --- | --- |
| C++17 | copy [`mtmod.h` and `mtmod.hpp`](../native) next to your source | `MTMOD_FUNCTION(add) { lua.push(lua.integer(1) + lua.integer(2)); }` |
| Rust | the crate [`native/rust`](../native/rust) | `mtmod::function!(add, \|lua\| Ok(lua.integer(1)? + lua.integer(2)?));` |

Both turn an exception or a panic into `nil` and a message. Do not let one leave your
function in another language: it would go through C code.

## Rules

- Use `call` only inside the body, on the thread that it runs on. A worker thread never
  calls Lua or the game.
- Do not keep a Lua function. Call it before your body returns.
- If Lua runs out of memory it leaves your function in the middle, without cleaning up.

## What was checked

One test runs the C++ and the Rust example, and a probe that uses every function, in two
places: on Linux and macOS with a stand-in for UE4SS, and on Windows in the Lua of the real
`UE4SS.dll` 4.0.0 with the `mtmod.dll` that is installed. Not run: the real game, Wine.
