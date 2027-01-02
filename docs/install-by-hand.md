# Install by hand

After this page a mod runs from files you copied yourself. You need a browser and unzip.
You do not download or run `mtpm` or `mtmod`.

[mtpm](../README.md#install-a-mod-on-a-server) is the better way. By hand you get:

- no check that the files were built from the author's repository;
- no VirusTotal check, and no record of what was scanned;
- no check that the mod fits your game build and this host, or that your settings are
  valid;
- no updates, lock file, rollback or uninstall.

Start with a game folder that has no UE4SS in it. Stop the game or the server.

## What to download

| File | For |
| --- | --- |
| [`UE4SS_v4.0.0.zip`](https://github.com/UE4SS-RE/RE-UE4SS/releases/download/v4.0.0/UE4SS_v4.0.0.zip) | the loader |
| [Federation source ZIP, `v0.0.1-rc.8`](https://github.com/rafal-zelek/motortown-mod-federation/archive/refs/tags/v0.0.1-rc.8.zip) | the Lua host |
| [`motortown-federation-version.dll`](https://github.com/rafal-zelek/motortown-mod-federation/releases/download/v0.0.1-rc.8/motortown-federation-version.dll) | dedicated server only |
| `mtmod-federation.zip` from the mod's release page | the mod |

`mtmod-federation.zip` holds `dedicated.zip` or `client.zip`. A release with several mods
holds one ZIP per mod, named by its id. Unpack that inner ZIP too.

## Where the files go

`Win64` is `MotorTown/Binaries/Win64` in the game or server folder. `<id>` is the `id` in
the mod's `payload/mtmod-runtime.json`.

| Take | From | Put it at |
| --- | --- | --- |
| `ue4ss/UE4SS.dll`, `ue4ss/LICENSE` | UE4SS ZIP | `Win64/ue4ss/` |
| `ue4ss/UE4SS_SDK_Backends/UE4SS.json` | UE4SS ZIP | `Win64/ue4ss/UE4SS_SDK_Backends/` |
| **client:** `dwmapi.dll` | UE4SS ZIP | `Win64/dwmapi.dll` |
| **server:** `motortown-federation-version.dll` | release asset | `Win64/version.dll` (rename it) |
| `runtime/lua/host.lua`, `runtime/lua/json.lua` | source ZIP | `Win64/ue4ss/Mods/MTModHost/Scripts/` |
| `runtime/native/mtmod.dll`, in releases that have it | source ZIP | `Win64/ue4ss/Mods/MTModHost/Scripts/` |
| `runtime/entrypoints/static.lua` | source ZIP | `Win64/ue4ss/Mods/MTModHost/Scripts/main.lua` (rename it) |
| everything inside `payload/` | mod ZIP | `mtmod/mods/<id>/` |

Copy nothing else from the UE4SS ZIP. Its `Mods` folder turns on console and cheat mods.

Create the empty folder `mtmod/data/<id>/`. The mod keeps its files there.

## Four text files

`Win64/ue4ss/UE4SS-settings.ini`:

```ini
[General]
EnableHotReloadSystem= 0
EnableAutoReloadingLuaMods= 0
EnableDebugKeyBindings= 0
[Debug]
ConsoleEnabled= 0
GuiConsoleEnabled= 0
GuiConsoleVisible= 0
```

`Win64/ue4ss/Mods/mods.txt`:

```text
MTModHost : 1
```

`mtmod/runtime-index.json` lists the mods that start. Use `"target":"client"` in the game.
For more mods, add their ids to the list, each after the mods it depends on.

```json
{"version":1,"target":"dedicated","mods":["rafal.production-export"]}
```

`mtmod/config/<id>.json` holds the settings. Copy the mod ZIP's `effective-config.json`
there and give it that name. It holds the defaults, and you can edit it.

Releases made with Federation `v0.0.1-rc.8` or older hold an empty one:
`{"config":{},"features":{}}`. Then write the values yourself: `features` from the
`default` of each `[features.…]` in `mod.toml`, `config` from `config.defaults.toml`. For
`rafal.production-export@1.0.0-rc.5`:

```json
{
  "features": {"auto_repair": false, "resume": false, "stuck_log": false, "telemetry": true},
  "config": {
    "auto_repair": {"threshold": 0.1},
    "resume": {"checkpoint_interval": 5},
    "stuck_log": {"interval_seconds": 3, "radius_m": 3, "window_seconds": 45}
  }
}
```

## Start it

Under Wine or Proton set this for the game first, or nothing loads:

| | |
| --- | --- |
| server | `WINEDLLOVERRIDES="version=n,b"` |
| client | `WINEDLLOVERRIDES="dwmapi=n,b"` |

The log is `Win64/ue4ss/UE4SS.log`. `[MTModHost] mod <id> is inactive: …` there says why a
mod did not start.

## The same with a terminal

These commands built a server folder on macOS. Run them in an empty folder, with `GAME`
set to the server folder.

```sh
curl -LO https://github.com/UE4SS-RE/RE-UE4SS/releases/download/v4.0.0/UE4SS_v4.0.0.zip
curl -LO https://github.com/rafal-zelek/motortown-mod-federation/archive/refs/tags/v0.0.1-rc.8.zip
curl -LO https://github.com/rafal-zelek/motortown-mod-federation/releases/download/v0.0.1-rc.8/motortown-federation-version.dll
curl -LO https://github.com/rafal-zelek/motortown-companion/releases/download/v0.1.0-rc.5/mtmod-federation.zip
unzip -q UE4SS_v4.0.0.zip -d ue4ss-release
unzip -q v0.0.1-rc.8.zip
unzip -q mtmod-federation.zip -d release
unzip -q release/dedicated.zip -d package

W="$GAME/MotorTown/Binaries/Win64"
S=motortown-mod-federation-0.0.1-rc.8/runtime
mkdir -p "$W/ue4ss/UE4SS_SDK_Backends" "$W/ue4ss/Mods/MTModHost/Scripts"
cp ue4ss-release/ue4ss/UE4SS.dll ue4ss-release/ue4ss/LICENSE "$W/ue4ss/"
cp ue4ss-release/ue4ss/UE4SS_SDK_Backends/UE4SS.json "$W/ue4ss/UE4SS_SDK_Backends/"
cp motortown-federation-version.dll "$W/version.dll"
cp $S/lua/host.lua $S/lua/json.lua "$W/ue4ss/Mods/MTModHost/Scripts/"
cp $S/entrypoints/static.lua "$W/ue4ss/Mods/MTModHost/Scripts/main.lua"
printf '%s\n' '[General]' 'EnableHotReloadSystem= 0' 'EnableAutoReloadingLuaMods= 0' \
  'EnableDebugKeyBindings= 0' '[Debug]' 'ConsoleEnabled= 0' 'GuiConsoleEnabled= 0' \
  'GuiConsoleVisible= 0' > "$W/ue4ss/UE4SS-settings.ini"
echo 'MTModHost : 1' > "$W/ue4ss/Mods/mods.txt"

ID=rafal.production-export
mkdir -p "$GAME/mtmod/mods/$ID" "$GAME/mtmod/config" "$GAME/mtmod/data/$ID"
cp -R package/payload/. "$GAME/mtmod/mods/$ID/"
echo '{"version":1,"target":"dedicated","mods":["'$ID'"]}' > "$GAME/mtmod/runtime-index.json"
cat > "$GAME/mtmod/config/$ID.json" <<'EOF'
{
  "features": {"auto_repair": false, "resume": false, "stuck_log": false, "telemetry": true},
  "config": {
    "auto_repair": {"threshold": 0.1},
    "resume": {"checkpoint_interval": 5},
    "stuck_log": {"interval_seconds": 3, "radius_m": 3, "window_seconds": 45}
  }
}
EOF
```

You can compare the first file's SHA-256 with what `mtpm` requires,
`251ad0d1381a241750e036f5918cbf2b5d7ec58ebc608cb2dd09d459d0c81e45`, and the DLL with
`SHA256SUMS` of the Federation release.

## What was checked

- The server folder above holds the same files as one made by `mtpm add` with the same mod,
  with the same content. `mtpm` also keeps its own files (`motortown.toml`,
  `motortown.lock`, `.mtpm/`) and an empty `mtmod/control/.keep` for hot reload. The
  config file differs only in layout.
- The client loader and host files are the same bytes as `mtpm` installs.
- The Lua host loaded the mod from both kinds of folder, with stand-ins for the UE4SS
  functions.

Not checked: the real game or server, Windows, Wine, and dragging files in a file
manager.

## Switch to mtpm later

`mtpm` does not take over files it did not write. `add` stops with
`runtime path … belongs to an unmanaged installation`. Delete these, then run it:

- `Win64/ue4ss/`, and `Win64/version.dll` or `Win64/dwmapi.dll`
- `mtmod/runtime-index.json`
- `mtmod/mods/`

`mtmod/data/` stays. `mtpm` writes `mtmod/config/<id>.json` again from
[`motortown.toml`](mtpm.md), so put your changed settings there.
