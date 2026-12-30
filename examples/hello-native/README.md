# Hello Native

The smallest mod with a DLL: Lua loads it, and every minute `UE4SS.log` gets
`[hello-native] Hello, Motor Town, from C++`. Not run in the game, on Windows or under
Wine. Start with [Hello Mod](../hello-mod/README.md) if Lua is enough for you.

```text
hello-native/
├── creator-release.toml            name, version, settings and the DLL's path
├── src/hello.cpp                   the DLL's source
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

Then pack it, in a Git repository with a commit:

```sh
mtmod bundle ./mod --output dist
```

The [release workflow](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/github-actions.md)
runs `build.py` itself; publish as in
[Write a mod](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/authors.md#publish).

## How Lua and the DLL talk

UE4SS keeps Lua inside `UE4SS.dll` and exports none of its functions, so a DLL cannot
take arguments from Lua or return values to it. `main.lua` writes the name to
`name.txt` in the mod's data folder, calls `hello_greet`, and reads `greeting.txt`.
The call runs on the game thread: keep it short. A crash in a DLL takes the server
down.

The DLL finds the data folder from its own path, so do not add
[`[native_reload]`](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/recipe.md#native_reload):
it loads a copy from another folder. A changed DLL needs a server restart.

## Server or client

The recipe says `target = "dedicated"`. The same x64 DLL and Lua are meant for
`"client"` or `["dedicated", "client"]` too.
