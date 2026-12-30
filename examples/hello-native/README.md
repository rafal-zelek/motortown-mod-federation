# Hello Native

The smallest mod with a DLL: Lua loads it, and every minute `UE4SS.log` gets
`[hello-native] Hello, Motor Town, from C++`. Not run in the game, on Windows or under
Wine; only in an emulator, with the Lua code of the real `UE4SS.dll`. Start with [Hello Mod](../hello-mod/README.md) if Lua is enough for you.

```text
hello-native/
├── creator-release.toml            name, version, settings and the DLL's path
├── src/hello.cpp                   the DLL's source
├── src/mtmod.hpp                   exchanges values with Lua, a copy of native/mtmod.hpp
├── build.py                        builds mod/native/hello.dll
├── mod/                            installed on the server
│   ├── Scripts/main.lua            loads and calls the DLL
│   └── native/hello.dll            made by build.py, not in Git
└── .github/workflows/release.yml   builds and publishes from GitHub Actions
```

Build the DLL. [uv](https://docs.astral.sh/uv/) fetches the compiler (Zig); run on macOS:

```sh
uv run build.py
```

Try it in a game or server folder that has
[hot reload](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/hot-reload.md)
on:

```sh
mtpm add --dev ../hello-native   # once, then start the game or server
mtmod reload you.hello-native    # after every edit of Lua or the recipe
```

After a new `build.py` run, stop the game, run `mtpm install` and start it again: the
reload of a changed DLL ends with `restart required`.

Pack it, in a Git repository with a commit:

```sh
mtmod bundle ./mod --output dist
```

The [release workflow](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/github-actions.md)
runs `build.py` itself; publish as in
[Write a mod](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/authors.md#publish).

## How Lua and the DLL talk

Lua calls the DLL like any other function:

```lua
local text, reason = greet(config.name)
```

```cpp
MTMOD_FUNCTION(hello_greet) {
    mtmod::Text name = lua.text(1);
    if (lua.failed()) return; // Lua gets nil and the reason
    …
    lua.push(mtmod::Text(greeting, size));
}
```

`src/mtmod.hpp` does the exchange. The original is
[`native/mtmod.hpp`](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/native/mtmod.hpp);
replace your copy when it changes. A DLL can take arguments, return up to 8 values and
call a Lua function that it got as an argument. The
[rules](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/lua-api.md#packageloadlibpath-symbol)
are in the Lua API page.

The call runs on the game thread: keep it short. A crash in a DLL takes the server
down. A changed DLL needs a server restart, or
[`[native_reload]`](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/recipe.md#native_reload),
which this example does not use.

## Server or client

The recipe says `target = "dedicated"`. The same x64 DLL and Lua are meant for
`"client"` or `["dedicated", "client"]` too.
