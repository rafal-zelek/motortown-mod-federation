# mtpm

Everything a server operator can do with `mtpm`: commands, the settings file, the lock
file and scan results. For a first install, see the
[README](../README.md#install-a-mod-on-a-server).

- [Commands](#commands)
- [Settings file](#settings-file)
- [Versions](#versions)
- [Lock file and `--locked`](#lock-file-and---locked)
- [Virus scan results](#virus-scan-results)
- [Untested game client](#untested-game-client)
- [UE4SS](#ue4ss)
- [Old copies of a mod](#old-copies-of-a-mod)
- [Mod data](#mod-data)
- [Passwords and API keys](#passwords-and-api-keys)
- [GitHub token](#github-token)

The outputs on this page come from a macOS machine and a stand-in server folder, not
from a running game.

## Commands

Run them in the server or game folder, with the game stopped. `mtpm` does not check that
it is stopped.

| Command | What it does |
| --- | --- |
| [`init`](#init) | creates `motortown.toml` |
| [`add`](#add) | adds a mod and installs it |
| [`install`](#install) | makes the folder match the settings file |
| [`plan`, `verify`](#plan-and-verify) | check without changing anything |
| [`update`, `outdated`](#update) | lists newer versions, or installs a version |
| [`remove`](#remove) | removes one mod |
| [`doctor`](#doctor) | finds changed files |
| [`uninstall`, `prune`](#uninstall-and-prune) | removes everything |
| [`security findings`](#virus-scan-results) | lists scan findings |
| [`auth`](#github-token) | saves an API key |
| [`ui`](#ui) | installs mods for the game client in the browser |

`add`, `install`, `plan`, `verify`, `security findings` and `update ID` print notes
about each mod first:

```text
rafal.production-export@1.0.0-rc.5 compatibility unknown: target game build is unavailable
rafal.production-export@1.0.0-rc.5 replaces standalone UE4SS mods: ProductionExport, ProductionExportReload (refused while UE4SS would load one)
VirusTotal: 0 of 65 engines flag this package (scanned 2026-12-29) https://www.virustotal.com/gui/file/c18c…
Hot reload is off (runtime.hot_reload = false): …
```

The outputs below leave the notes out.

Options of all commands except `auth` and `ui`:

| Option | Meaning |
| --- | --- |
| `--file PATH` | settings file, default `motortown.toml` |
| `--lockfile PATH` | default: the settings file's name with `.lock` |
| `--strict` | refuse a mod that was not tested with your game build or [client EXE](#untested-game-client) |
| `--trusted-root PATH` | use this [Sigstore root](security-model.md#sigstore-keys) |
| `--vt-key-stdin` | read a VirusTotal key from standard input |

### `init`

```sh
mtpm init
```

Prints nothing. The target is `dedicated` or `client`, after the game program found in
the folder. If it finds none, say which:

```sh
mtpm init --target client
```

### `add`

```sh
mtpm add https://github.com/rafal-zelek/motortown-companion@1.0.0-rc.5 --feature auto_repair=true
```

```text
Attested by GitHub: built by github.com/rafal-zelek/motortown-companion, released through Mod Federation v0.0.1-rc.7
Restart required: package files changed
```

`github:owner/repository@version` is the short form of the address.

| Option | Meaning |
| --- | --- |
| `--feature NAME=true` | turn a switch of the mod on or off |
| `--config KEY=VALUE` | a setting of the mod; `a.b=1` for a nested one |
| `--allow FINGERPRINT`, `--allow no-scan` | accept a [scan result](#virus-scan-results), or that there is none |
| `--allow unknown-build` | accept a mod that was not tested with your [client EXE](#untested-game-client) |

All can repeat. The mod's page lists its switches and settings.

#### `add --dev`

For authors: installs your own working copy, without a release. It needs
[`hot_reload = true`](#settings-file).

```sh
mtpm add --dev ../hello-mod
```

```text
you.hello-mod@0.1.0-dev DEV (unverified, from /home/you/hello-mod)
Restart required: package files changed
```

The path is the folder with `creator-release.toml`, or a recipe file. `--build FOLDER` names
the folder with the finished files, relative to the recipe; the default is `mod`.
`--feature` and `--config` work, `--allow` does not. `mtpm install` packs the folder again;
[`mtmod reload`](mtmod.md#reload) does it while the game runs.

`add` with a GitHub address replaces the working copy, and `add --dev` replaces the release.
Settings and data stay. All commands mark the mod as `DEV (unverified, from …)`, and
[`--locked`](#lock-file-and---locked) refuses it. [The whole loop](hot-reload.md)

### `install`

Run it after you edit the settings file. It takes `--allow`.

```sh
mtpm install
```

```text
Restart required: package files changed
```

The line is missing if no file changed. For `install --locked`, see
[below](#lock-file-and---locked).

### `plan` and `verify`

`plan` shows what `install` would do. `verify` downloads the mods and checks
attestations, files and settings. Neither changes mods or your files. Both take
`--locked`.

```sh
mtpm plan
```

```text
install rafal.production-export@1.0.0-rc.5 from rafal-zelek/motortown-companion (dedicated.zip)
```

A mod that comes only because another one needs it ends with `, needed by <mod>`. Check its
repository too: a dependency runs with the same rights.

`verify` prints only the notes. No error means that all is well.

### `update`

```sh
mtpm update rafal.production-export --to 1.0.0-rc.4
```

```text
Restart required: package files changed
```

It takes `--allow`. It can also go back to an older version, as long as that release is
still on GitHub.

`mtpm update --check`, or `mtpm outdated`, prints a line `ID current -> newest` for each
mod with a newer final release. Test releases do not count. A mod without any final
release gets its own line, and the other mods are still checked:

```text
rafal.production-export 1.0.0-rc.5: no newer final release
```

### `remove`

Removes a mod and what only that mod needed. Its [data](#mod-data) stays.

```sh
mtpm remove rafal.production-export
```

```text
Restart required: package files changed
```

### `doctor`

Lists installed files that someone changed, deleted or added.

```sh
mtpm doctor
```

```text
MotorTown/Binaries/Win64/ue4ss/UE4SS.log is missing or older than the last install: the game was not started since, or it did not load UE4SS
modified mtmod/mods/rafal.production-export/Scripts/main.lua
```

It ends with `No recorded drift` if nothing differs. A [DEV mod](#add---dev) gets its own
line.

### `uninstall` and `prune`

`uninstall` removes all mods and UE4SS. Your settings file, mod data, `mods.txt` and
`UE4SS-settings.ini` stay. `prune` then deletes the lock file, and with `--profile` also
the settings file. All three print nothing on success.

```sh
mtpm uninstall
mtpm prune --profile
```

### `ui`

Opens the Mods page in your browser: add an author's GitHub repository, read about its
mods, install, update, repair and remove them. It is for the game client only, and it
checks the same as `mtpm install`.

```sh
mtpm ui --game "/path/to/Motor Town"
```

```text
http://127.0.0.1:57831/#…
Keep this running while you use the page. Ctrl-C stops it.
```

The address works only on this computer, and only with the part after `#`. Leave the
command running while you use the page; Ctrl-C stops it.

| Option | Meaning |
| --- | --- |
| `--game PATH` | the folder that contains `MotorTown`; on Windows the default is the game in your Steam libraries |
| `--dir PATH` | records and downloads; default `mtpm/ui` in the user's settings folder. Use one per game folder |
| `--listen ADDRESS` | a loopback address, default `127.0.0.1:0`, which is any free port |
| `--no-browser` | only print the address |

It does not use `motortown.toml` of the game folder. Mods in one folder are managed from
one place: after `mtpm add`, or after another launcher installed mods there, the page
refuses to change them. A running game is noticed only on Windows. This page was run on
macOS with a stand-in game folder, not on Windows and not with the real game.

## Settings file

`motortown.toml`, after `add` with a setting:

```toml
schema = 'motortown/v1'

[project]
name = 'motortown'

[target]
type = 'dedicated'
game = 'MotorTown'
root = '.'

[install]
restart_policy = 'report'

[dependencies.'rafal.production-export']
version = '1.0.0-rc.5'
source = 'github:rafal-zelek/motortown-companion'
package_path = 'dedicated'

[dependencies.'rafal.production-export'.config.auto_repair]
threshold = 0.2
```

When `mtpm` writes to this file, it changes only the lines it must. Your comments stay.

| Key | Meaning |
| --- | --- |
| `target.type` | `"dedicated"` (default) or `"client"` |
| `target.root` | the server or game folder; a relative path starts at the settings file |
| `target.game_build` | your game build, such as `"0.7.21-B1194"`; lets `mtpm` say if a mod was tested with it |
| `runtime.hot_reload` | `true` allows [`mtmod reload`](mtmod.md#reload) and [`add --dev`](#add---dev) |
| `install.strict_compatibility` | the same as `--strict` |
| `install.restart_policy` | `"none"` hides the `Restart required` line |
| `security.require_independent` | refuse a mod without a report from [your own lookup](#virus-scan-results) |
| `source.type`, `source.repository` | `"github-release"` and the repository, for mods without their own `source` |
| `secrets` | see [Passwords and API keys](#passwords-and-api-keys) |

Per mod, in `[dependencies."<id>"]`:

| Key | Meaning |
| --- | --- |
| `version` | required, exact; not with `dev` |
| `source` | `"github:owner/repository"` |
| `package_path` | which package of the release; `add` sets it |
| `features`, `config` | your choices; the rest keeps the mod's defaults |
| `keep_replaced` | see [Old copies of a mod](#old-copies-of-a-mod) |
| `security` | the `security` keys, for this mod only |
| `commit`, `asset` | pin a build of a commit, or a file name |
| `dev`, `build` | a [working copy](#add---dev) instead of `version` and `source`; a relative path starts at the settings file |

## Versions

| After `@` | Installs |
| --- | --- |
| `1.2.3`, `1.2.3-rc.1` | that version of the mod |
| `latest` | the newest final release |
| `latest-compatible` | the final release that best fits `target.game_build` |
| a full commit SHA | the attested snapshot of that commit; needs a [token](#github-token), and works for 7 days |

`add` writes the exact version to the settings file. Nothing updates by itself.

The version is the mod's, which can differ from the release tag. The release tagged
`v0.1.0-rc.5` of motortown-companion holds version `1.0.0-rc.5`.

If a release holds several mods, add the path of one:
`https://github.com/owner/repository/path@latest`.

## Lock file and `--locked`

`motortown.lock` records the exact releases, hashes, settings and attesting workflow.
Keep it with `motortown.toml`. Use `--locked` for automatic starts and deployments: it
installs only what the lock says and never writes the two files.

```sh
mtpm install --locked
```

```text
Installation is already current
```

| Situation | `install --locked` |
| --- | --- |
| nothing changed | `Installation is already current`, no network |
| installed files are missing | downloads the locked release files and restores them |
| a file was edited, or added to a mod's folder | refuses |
| settings and lock disagree | refuses and lists the differences |
| no lock file | refuses |
| a [DEV mod](#add---dev) in the settings or the lock | refuses |
| a secret has a new value | writes it, no network |
| another `mtpm` program, or `--strict` changed | checks everything again over the network |

For a DEV mod the lock holds only its name, in `dev = […]`.

The download of locked releases does not use the GitHub API, so it needs no token and
has no hourly limit. Commit snapshots are the exception. "No network" also means no
check for new versions or new scan results.

To go back, restore your saved `motortown.toml` and `motortown.lock` together and run
`mtpm install --locked`.

## Virus scan results

The author's release can carry a VirusTotal result. `mtpm` prints it with a link. You
need no VirusTotal key.

| Result | What `mtpm` does |
| --- | --- |
| no engine flags the mod | installs it |
| engines flag the mod | installs nothing and lists the findings |
| no result | installs nothing |

To install anyway, open the link, then run the command again with the `--allow` that the
message names:

```sh
mtpm add https://github.com/OWNER/REPOSITORY@1.0.0 --allow <fingerprint>   # flagged
mtpm add https://github.com/OWNER/REPOSITORY@1.0.0 --allow no-scan         # not scanned
```

These two were not run here: they need a flagged or unscanned release.

`mtpm` records your decision in the settings file, for exactly that package:

```toml
[dependencies."<id>".security]
acknowledge_findings = ["<fingerprint>"]
allow_unscanned = ["<SHA-256 of the package>"]
```

`install --locked` then needs no flag. A new version or a new finding needs a new
decision. `--allow` works with `add`, `install` and `update`, not with `--locked`.
`no-scan` covers every mod that one command installs.

**Your own lookup.** With a VirusTotal key, `mtpm` also asks VirusTotal by hash and uses
the newer result. Save the key with `mtpm auth vt`, or set `MOTORTOWN_VT_API_KEY`.
`mtpm` never uploads anything.

`mtpm security findings` lists each finding, the author's comment and the fingerprint.
It takes `--locked`.

## Untested game client

For the game client, `mtpm` compares the SHA-256 of the game's EXE with the list of the
mod. `--strict` refuses a mod that does not list yours, for example after a game update:

```text
you.hello-mod@0.1.0: compatibility unknown: the mod was not tested with this client EXE, sha256 0b4c….
  Look for a version of the mod that was tested with it
Nothing was installed. To accept this anyway, run the same command again with --allow unknown-build
```

`--allow unknown-build` records your decision for exactly this package and this EXE:

```toml
[dependencies."<id>".security]
allow_unknown_build = ["<SHA-256 of the package>:<SHA-256 of the EXE>"]
```

`install --locked --strict` then passes until the game or the mod changes. It covers every
mod that one command installs. It accepts nothing else: not a mod that is known not to
work, not a server's unknown `target.game_build`, and never a missing attestation.

This ran only in tests, with stand-in releases and a stand-in EXE.

## UE4SS

`mtpm` installs the official UE4SS 4.0.0, pinned by hash, when a mod needs it. It turns
off the UE4SS consoles, debug keys and reload triggers.

| Target | Starts UE4SS | Set under Wine or Proton |
| --- | --- | --- |
| `dedicated` | `version.dll`, built by this project; the server does not load UE4SS's own proxy | `WINEDLLOVERRIDES="version=n,b"` |
| `client` | `dwmapi.dll`, from UE4SS | `WINEDLLOVERRIDES="dwmapi=n,b"` |

Keep what you already have in that variable and add to it with `;`.

- `mtpm` refuses if the game program is there but cannot load UE4SS. Without the
  program it installs with a warning.
- Another UE4SS version, or a `version.dll` or `dwmapi.dll` that `mtpm` did not
  install, must be moved away first.
- The UE4SS mods `CheatManagerEnablerMod`, `ConsoleCommandsMod`, `ConsoleEnablerMod`
  and `Keybinds` must be off.
- `MTMOD_UE4SS_ARCHIVE=/path/to/UE4SS_v4.0.0.zip` uses a local copy instead of the
  download.

## Old copies of a mod

A mod can name plain UE4SS mods that it replaces. While UE4SS would still load one,
`mtpm` refuses, because the mod would run twice. It does not change the old files.
Remove the old folder in `ue4ss/Mods/`, or set `<Name> : 0` in `mods.txt` and delete its
`enabled.txt`.

To run both on purpose:

```toml
[dependencies."rafal.production-export"]
keep_replaced = ["ProductionExport"]
```

(Add the key to the mod's existing table, then run `mtpm install`.)

## Mod data

Mods save files in `mtmod/data/<mod-id>/`. `mtpm` creates the folder and never changes
its content, not even on `remove` or `uninstall`. The game's account must be able to
write there. Back it up with the game stopped.

## Passwords and API keys

`mtpm` can write a secret into a JSON file of the server, so that it is not in
`motortown.toml`.

```toml
[secrets]
"DedicatedServerConfig.json#/HostWebAPIServerApiKey" = "env:SERVER_API_KEY"
```

```sh
SERVER_API_KEY=... mtpm install
```

The left side is a file in the server folder, `#`, and the path of the key. The right
side is `env:NAME` or `file:/absolute/path`. On Linux and macOS the JSON file becomes
readable by its owner only. The value stays after `uninstall`. A file that a mod owns
cannot be used.

## GitHub token

Mods come from public repositories, so no token is needed. GitHub limits requests
without one to 60 per hour per network address. A token helps there, and is required for
commit snapshots.

```sh
export MOTORTOWN_GITHUB_TOKEN=<token>
```

Or save it in the system's password store: `mtpm auth github` asks for it, and
`mtpm auth vt` does the same for VirusTotal. Both need a terminal; saving and
deleting keys was not run for this page.

```sh
mtpm auth vt status
```

```text
macOS Keychain available=false source=none
```

`mtpm auth vt logout` deletes a saved key.
