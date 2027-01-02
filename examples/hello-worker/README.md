# Hello Worker

A DLL with a thread of its own that survives hot reloads. The thread counts, and every
minute `UE4SS.log` gets `[hello-worker] the worker counted to 5731`. New to DLLs? Start with
[Hello Native](../hello-native/README.md).

```text
hello-worker/
├── creator-release.toml    name, version, settings and the DLL's path
├── src/worker.cpp          the thread, its start, its count and its shutdown
├── src/mtmod.hpp           a copy of native/mtmod.hpp
├── build.py                builds mod/native/worker.dll
└── mod/Scripts/main.lua    starts the thread and logs the count
```

Build it, then try it in a game or server folder that has
[hot reload](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/hot-reload.md)
on:

```sh
uv run build.py
mtpm add --dev ../hello-worker   # once, then start the game or server
mtmod reload you.hello-worker    # after every edit, for C++ after build.py
```

On a reload the host calls `MTMOD_SHUTDOWN` in `src/worker.cpp`, which ends the old thread.
Then the new copy of the DLL starts its own, and the count begins again. What must survive
belongs outside the DLL, such as in a file. The rules are in
[A mod with a DLL](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/hot-reload.md#a-mod-with-a-dll).

To publish it, also copy `.github` from
[hello-native](https://github.com/rafal-zelek/motortown-mod-federation/tree/main/examples/hello-native).

Not run in the game or on Windows. A test builds the same source for macOS and Linux and
reloads it there.
