# Hello Mod

A working mod: it writes a message to `UE4SS.log` every minute. With `count_starts` on,
it also counts server starts in a file. Copy the folder to start your own mod; the
steps are in
[Write a mod](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/authors.md).

```text
hello-mod/
├── creator-release.toml            name, version and settings
├── mod/                            installed on the server
│   └── Scripts/
│       ├── main.lua                starts first
│       └── counter.lua             loaded with require("counter")
└── .github/workflows/release.yml   publishes from GitHub Actions
```

Try it in a game or server folder that has
[hot reload](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/hot-reload.md)
on:

```sh
mtpm add --dev ../hello-mod      # once, then start the game or server
mtmod reload you.hello-mod       # after every edit
```

Pack it, in a Git repository with a commit:

```sh
mtmod bundle ./mod --output dist
```

Without a VirusTotal key this prints `vt_status=skipped_no_credentials` and the path of
`dist/release-manifest.json`. `mtpm` does not install this bundle: only the
release workflow attests one.
