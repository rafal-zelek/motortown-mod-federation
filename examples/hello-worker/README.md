# Hello Worker

A DLL with a thread of its own that survives hot reloads. It counts its calls, and the
thread saves the count to a file, so that the game never waits for the disk. Every minute
`UE4SS.log` gets `[hello-worker] call 7`. New to DLLs? Start with
[Hello Native](../hello-native/README.md).

```text
hello-worker/
├── creator-release.toml    name, version, settings and the DLL's path
├── src/worker.cpp          the count, the thread that saves it, and the shutdown
├── src/mtmod.h, mtmod.hpp  copies from native/
├── build.py                builds mod/native/worker.dll
└── mod/Scripts/main.lua    calls the DLL and logs the count
```

Build it, then try it in a game or server folder that has
[hot reload](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/hot-reload.md)
on:

```sh
uv run build.py
mtpm add --dev ../hello-worker   # once, then start the game or server
mtmod reload you.hello-worker    # after every edit, for C++ after build.py
```

On a reload the host calls `MTMOD_SHUTDOWN` in `src/worker.cpp`. The old thread saves the
last count to `mtmod/data/you.hello-worker/counter.txt` and ends. Then the new copy of the
DLL reads it and counts on. The rules are in
[A mod with a DLL](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/hot-reload.md#a-mod-with-a-dll).

To publish it, also copy `.github` from
[hello-native](https://github.com/rafal-zelek/motortown-mod-federation/tree/main/examples/hello-native).

Not run in the game or under Wine. CI runs the same source on Windows in the Lua of the real
`UE4SS.dll`.
