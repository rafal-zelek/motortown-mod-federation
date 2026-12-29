# Hello Mod

A complete, working mod. It prints a message to `UE4SS.log` every minute. If the
server owner turns on `count_starts`, it also counts server starts in a file.

Copy this folder to start your own mod. The steps are in
[Write a mod](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/authors.md).

```text
hello-mod/
├── creator-release.toml            name, version and settings of the mod
├── mod/                            everything in here is installed on the server
│   └── Scripts/
│       ├── main.lua                starts first: reads settings, runs a timer
│       └── counter.lua             a module, loaded with require("counter")
└── .github/workflows/release.yml   publishes the mod from GitHub Actions
```

## Try it

Run these in your copy, next to a clone of `motortown-mod-federation`.

Pack it, without a signature. The folder must be a Git repository with a commit.

```sh
mtmod bundle ./mod --unsigned --output dist
```

```text
vt_status=skipped_no_credentials
sign_status=skipped_by_flag
/home/you/hello-mod/dist/release-manifest.json
```

Run it without the game. This needs [uv](https://docs.astral.sh/uv/) and a C++ compiler.

```sh
uv run --with lupa python ../motortown-mod-federation/runtime/tests/run.py \
  --mod-dist mod --mod-recipe creator-release.toml
```

The last two lines are your mod: once with default settings, once with every
feature on.

```text
Mod you.hello-mod: loaded, 1 registrations, reloaded and unloaded cleanly
Mod you.hello-mod: loaded, 1 registrations, reloaded and unloaded cleanly
```

On a server, `UE4SS.log` shows this:

```text
[hello-mod] loaded, message every 60 s
[hello-mod] Hello from Lua
```
