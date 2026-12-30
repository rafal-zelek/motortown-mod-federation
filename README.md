# MotorTown Mod Federation

Install and publish Lua mods for Motor Town.

- `mtpm` installs a mod from its author's GitHub releases into a dedicated server or a
  game client. It is an installer: it does not start or watch the game.
- `mtmod` is the mod author's tool. The release workflow runs it for you.

UE4SS loads the mods, and `mtpm` installs it.

## Why

- One command installs, updates or removes a mod.
- `mtpm` installs only what GitHub attests was built from the author's repository. No
  author keys.
- A flagged or missing VirusTotal result stops the install until you accept that file.
- A lock file repeats the same install, without the GitHub API.
- It does not overwrite files you edited.

A mod can do anything the game process can. The attestation says where a mod came from,
not that it is safe.

## Whole server in one file

[`compose.yaml`](examples/compose/compose.yaml) installs the listed mods and runs the
dedicated server with Docker Compose. Put the server files from your Steam install in a
`server` folder next to it, then:

```sh
sudo chown -R 1000:1000 server
docker compose up -d
```

No Steam password goes into the file. An optional download with a QR code login is in it
too. The mod steps were run; that download and the server start were not.
[Read this first](docs/containers.md#whole-server-in-one-file)

## Install a mod on a server

Without `mtpm`, you can [copy the files in by hand](#install-by-hand).

Stop the server. In the server folder, the one that contains `MotorTown/`, on Linux:

```sh
curl -L https://github.com/rafal-zelek/motortown-mod-federation/releases/download/v0.0.1-rc.8/motortown-federation-linux-amd64.tar.gz | tar -xz --strip-components=1 motortown-federation-linux-amd64/mtpm
./mtpm init
./mtpm add https://github.com/rafal-zelek/motortown-companion@1.0.0-rc.5
```

The mod in this example is a test release of
[motortown-companion](https://github.com/rafal-zelek/motortown-companion). `add` printed
this, run on macOS in a stand-in server folder; nothing here was run in the game:

```text
rafal.production-export@1.0.0-rc.5 compatibility unknown: target game build is unavailable
rafal.production-export@1.0.0-rc.5 replaces standalone UE4SS mods: ProductionExport, ProductionExportReload (refused while UE4SS would load one)
VirusTotal: 0 of 65 engines flag this package (scanned 2026-12-29) https://www.virustotal.com/gui/file/c18c…
Hot reload is off (runtime.hot_reload = false): …
Attested by GitHub: built by github.com/rafal-zelek/motortown-companion, released through Mod Federation v0.0.1-rc.7
Restart required: package files changed
```

Start the server. Under Wine or Proton, set this for it, or no mod starts:

```sh
export WINEDLLOVERRIDES="version=n,b"
```

The mods write to `MotorTown/Binaries/Win64/ue4ss/UE4SS.log`.

**Windows:** take `mtpm.exe` from the `windows` ZIP on the
[releases page](https://github.com/rafal-zelek/motortown-mod-federation/releases), put
it in the server folder and run `.\mtpm.exe` with the same arguments. These steps were
not run on Windows.

**Game client:** the same commands in the game folder, for mods made
[for the client](docs/recipe.md#target). Not tested in the real game.

## Install by hand

You need only a browser and unzip: unpack the UE4SS release, the Federation source ZIP and
the mod's `mtmod-federation.zip`, copy files into the game folder and write four small text
files. You give up the attestation, VirusTotal and compatibility checks, and updates.
`mtpm` will not take such a folder over until you remove those files.
[Which files go where](docs/install-by-hand.md)

## Change, update, remove

Settings are in `motortown.toml`. Stop the server before each of these:

```sh
./mtpm install                                            # apply your edits of motortown.toml
./mtpm update rafal.production-export --to 1.0.0-rc.4     # another version
./mtpm remove rafal.production-export
```

Each prints `Restart required: package files changed` when files changed. Back up
`motortown.toml`, `motortown.lock` and `mtmod/data/`. [All commands](docs/mtpm.md)

## Make a mod

A mod is a Lua script and a short `creator-release.toml`:

```lua
LoopInGameThreadWithDelay(mtmod_context.config.interval_seconds * 1000, function()
    print("[hello-mod] " .. mtmod_context.config.message .. "\n")
end)
```

Copy the [example mod](examples/hello-mod/README.md) and follow
[Write a mod](docs/authors.md). For a mod that ships a DLL, copy
[Hello Native](examples/hello-native/README.md).

## Docs

| Run a server | Write mods |
| --- | --- |
| [mtpm](docs/mtpm.md) | [Write a mod](docs/authors.md) |
| [Docker Compose and Kubernetes](docs/containers.md) | [Lua API](docs/lua-api.md) |
| [Troubleshooting](docs/troubleshooting.md) | [Recipe](docs/recipe.md) |
| [Security model](docs/security-model.md) | [Release workflow](docs/github-actions.md) |
| [Install by hand](docs/install-by-hand.md) | [mtmod](docs/mtmod.md) |
| | [Mod catalog](docs/catalog.md) |
| | [Develop with hot reload](docs/hot-reload.md) |

For work on Federation itself: [the Lua host](runtime/README.md). For launchers: the Go
[client API](docs/client-api.md).

## Tools

Binaries for Linux, macOS and Windows are on the
[releases page](https://github.com/rafal-zelek/motortown-mod-federation/releases). Or
build them in a clone:

```sh
go build -o bin/ ./cmd/...
```

[MIT license](LICENSE)
