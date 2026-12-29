# mtpm reference

`mtpm` installs mods on a server. For a first install, see
[Install a mod on your server](operators.md).

- [Commands](#commands)
- [Settings file](#settings-file)
- [Choosing a version](#choosing-a-version)
- [Lock file and `--locked`](#lock-file-and---locked)
- [Going back to an earlier version](#going-back-to-an-earlier-version)
- [Mods from several authors](#mods-from-several-authors)
- [Old copies of a mod](#old-copies-of-a-mod)
- [Mod data](#mod-data)
- [Passwords and API keys](#passwords-and-api-keys)
- [Virus scan results](#virus-scan-results)
- [UE4SS](#ue4ss)
- [Private repositories](#private-repositories)

## Commands

Stop the server before any command that changes files. `mtpm` does not check.

The examples leave out the keyring. Set it once per terminal, or add
`--keyring keyring.json` to each command:

```sh
export MOTORTOWN_TRUST_KEYRING=keyring.json
```

| Command | What it does | Needs keyring |
| --- | --- | --- |
| [`init`](#init) | creates the settings file | no |
| [`add`](#add) | adds a mod and installs it | yes |
| [`install`](#install) | makes the server match the settings file | yes |
| [`plan`](#plan) | shows what `install` would do | yes |
| [`verify`](#verify) | checks signatures, files and settings | yes |
| [`update`](#update), `outdated` | lists newer versions, or installs one | yes |
| [`remove`](#remove) | removes one mod | yes |
| [`doctor`](#doctor) | finds changed files | no |
| [`uninstall`](#uninstall) | removes all mods and UE4SS | no |
| [`prune`](#prune) | deletes the lock file after `uninstall` | no |
| [`security findings`](#security-findings) | shows virus scan results | yes |
| [`auth`](#auth) | saves an API key | no |
| [`trust rotate`](#trust-rotate) | replaces the keyring | no |

`add`, `install`, `plan`, `verify`, `update ID` and `security findings` print a few
notes about each mod first. These are normal:

```text
you.hello-mod@0.1.0 compatibility unknown: target game build is unavailable
VirusTotal: 0 of 70 engines flag this package (scanned 2026-12-29) https://www.virustotal.com/gui/file/7c88...
Hot reload is off (runtime.hot_reload = false): official UE4SS 4.0.0 with its reload triggers ...
```

The examples below show only what comes after them.

### `init`

Creates `motortown.toml` for the current folder. Prints nothing if it worked.

```sh
mtpm init
```

### `add`

Adds a mod to the settings file and installs it.

```sh
mtpm add https://github.com/you/hello-mod@latest
```

```text
Restart required: package files changed
```

With settings:

```sh
mtpm add https://github.com/you/hello-mod@0.1.0 --config interval_seconds=30 --feature count_starts=true
```

| Option | Meaning |
| --- | --- |
| `--config KEY=VALUE` | a setting; `a.b=1` for a nested one |
| `--feature NAME=true` | a switch, `true` or `false` |
| `--allow FINGERPRINT`, `--allow no-scan` | accept a [virus scan result](#virus-scan-results), or that there is none |

You can repeat all three.

### `install`

Makes the server match the settings file. Run it after you edit the file.

```sh
mtpm install
```

```text
Restart required: package files changed
```

If nothing changed, that line is missing. It takes `--allow`, like [`add`](#add). With `--locked`, it installs exactly what
the [lock file](#lock-file-and---locked) says:

```sh
mtpm install --locked
```

```text
Installation is already current
```

### `plan`

Shows what `install` would do and changes nothing. Also takes `--locked`.

```sh
mtpm plan
```

```text
install you.hello-mod@0.1.0 (dedicated.zip)
```

### `verify`

Downloads the mods, checks signatures, files and settings, and changes nothing. Also
takes `--locked`.

```sh
mtpm verify
```

No error means that everything is fine.

### `update`

Lists newer versions. `mtpm outdated` does the same.

```sh
mtpm update --check
```

```text
you.hello-mod 0.1.0 -> 0.2.0
```

Installs one of them:

```sh
mtpm update you.hello-mod --to 0.2.0
```

```text
Restart required: package files changed
```

It takes `--allow`, like [`add`](#add).

### `remove`

Removes a mod, and what only that mod needed. Its saved data stays.

```sh
mtpm remove you.hello-mod
```

```text
Restart required: package files changed
```

### `doctor`

Finds installed files that someone changed, deleted or added.

```sh
mtpm doctor
```

```text
modified mtmod/mods/you.hello-mod/Scripts/main.lua
```

If all is well, it prints `No recorded drift`.

It also reports if UE4SS did not start with the server. See
[The mod does not run](troubleshooting.md#the-mod-does-not-run).

### `uninstall`

Removes all mods and UE4SS. Your settings, mod data and files you changed stay.
Prints nothing if it worked.

```sh
mtpm uninstall
```

### `prune`

After `uninstall`, deletes the lock file. With `--profile`, also the settings file.
Prints nothing if it worked.

```sh
mtpm prune --profile
```

### `security findings`

Shows [virus scan results](#virus-scan-results) with every finding. Also takes `--locked`.

```sh
mtpm security findings
```

```text
VirusTotal: 1 of 70 engines flags this package (scanned 2026-12-29) https://www.virustotal.com/gui/file/7c88...
  ExampleAV: Trojan.Generic (malicious); the author says: false-positive (packed Lua file)
  fingerprint: 5f0c...
```

### `auth`

Saves a key in the system's password store. `vt` is VirusTotal, `github` is for
[private repositories](#private-repositories). It asks for the key.

```sh
mtpm auth vt
mtpm auth vt status
mtpm auth vt logout
```

`status` without a saved key, on a Mac:

```text
macOS Keychain available=false source=none
```

### `trust rotate`

Replaces the keyring with a newer one that is signed. Most servers do not need it:
see [Update the keyring on servers](trust.md#update-the-keyring-on-servers).

```sh
mtpm trust rotate --current keyring.json --candidate next.json \
  --signature next.sig --authority authority-public.pem
```

```text
Installed trust policy revision 2
```

### Common options

Options for all commands except `auth` and `trust`:

| Option | Default | Meaning |
| --- | --- | --- |
| `--file PATH` | `motortown.toml` | settings file |
| `--lockfile PATH` | settings file name with `.lock` | lock file |
| `--keyring PATH` | `MOTORTOWN_TRUST_KEYRING` | file with the authors' public keys |
| `--strict` | off | refuse mods not tested on your game build |
| `--non-interactive` | off | no effect: `mtpm` never asks. Kept for older scripts |
| `--vt-key-stdin` | off | read a VirusTotal key from standard input |

## Settings file

`motortown.toml` says which mods the server has. A complete example:

```toml
schema = "motortown/v1"

[project]
name = "motortown"

[target]
game = "MotorTown"
root = "."
game_build = "0.7.21-B1194"

[runtime]
hot_reload = false

[dependencies."you.hello-mod"]
version = "0.1.0"
source = "github:you/hello-mod"
package_path = "dedicated"

[dependencies."you.hello-mod".features]
count_starts = true

[dependencies."you.hello-mod".config]
interval_seconds = 30
```

After editing it, run `mtpm install` without `--locked`.

When `mtpm` records something in this file, it changes only those lines. Your
comments, quotes and order stay. If it cannot do that, it stops and changes nothing.

| Field | Default | Meaning |
| --- | --- | --- |
| `schema` | required | `"motortown/v1"` |
| `project.name` | required | any name; written to the lock file |
| `target.game` | required | `"MotorTown"` |
| `target.root` | `"."` from `init` | server folder; a relative path starts at the settings file |
| `target.game_build` | none | your game build; lets `mtpm` say if a mod was tested on it |
| `target.platform`, `target.loader`, `target.loader_version` | none | compared with what a mod asks for, if it asks |
| `target.mod_loader_version` | set for you | leave it out |
| `runtime.hot_reload` | `false` | allow [`mtmod reload`](lua-api.md#reload-while-you-develop) |
| `install.strict_compatibility` | `false` | same as always passing `--strict` |
| `install.restart_policy` | `"report"` from `init` | `"none"` hides the `Restart required` line |
| `security.require_independent` | `false` | refuse a mod without a VirusTotal report |
| `security.acknowledge_findings`, `security.allow_unscanned` | none | [accepted scan results](#virus-scan-results), for all mods |
| `source.type`, `source.repository` | none | `"github-release"` and the repository for mods without their own `source` |
| `secrets` | none | see [Passwords and API keys](#passwords-and-api-keys) |

For each mod, in `[dependencies."<id>"]`:

| Field | Meaning |
| --- | --- |
| `version` | required, exact, such as `"0.1.0"` |
| `source` | `"github:owner/repository"`; required unless `[source]` is set |
| `package_path` | which package in the release; `add` fills it in |
| `features`, `config` | your choices; everything else keeps the mod's default |
| `keep_replaced` | see [Old copies of a mod](#old-copies-of-a-mod) |
| `security` | the `security` fields above, for this mod only |
| `commit`, `asset` | pin a build from a commit, or a file name |

## Choosing a version

```sh
mtpm add https://github.com/you/hello-mod@latest
mtpm add https://github.com/you/hello-mod@0.1.0-rc.1
```

| After `@` | Installs |
| --- | --- |
| `latest` | the newest final release |
| `latest-compatible` | the final release that best fits your `game_build` |
| `0.1.0` or `0.1.0-rc.1` | that version |
| a full commit SHA | the signed build that GitHub Actions made for that commit; needs a GitHub token |

`add` writes the exact version it found to the settings file. Nothing updates by
itself.

If a release holds several mods, add the path:
`https://github.com/owner/repository/path@latest`.

## Lock file and `--locked`

`motortown.lock` records the exact version, file hashes and settings of every
installed mod. Keep it together with `motortown.toml`.

Use `install --locked` for automatic starts and deployments. It never changes
either file.

| Situation | `install --locked` |
| --- | --- |
| nothing changed since the last install | prints `Installation is already current`, no network |
| an installed file is missing | downloads the mod again and restores it |
| an installed file was edited | refuses |
| a file was added to a mod's folder | refuses |
| the settings file and the lock file disagree | refuses and lists the differences |
| there is no lock file | refuses |
| a password or API key has a new value | writes it, no network |
| `mtpm`, the keyring revision or `--strict` changed | checks everything again over the network |
| the signing key was revoked or has expired | refuses, see [Keys and trust](trust.md#installing-after-a-key-was-revoked) |

"No network" also means no check for new versions or new scan results.

When `--locked` does need the network, it downloads the locked release files of a
public repository directly. That needs no token and does not count against GitHub's
hourly API limit. Private repositories and mods pinned to a commit still use the API.

The signature, the key and all hashes are checked as always. Only commands without
`--locked` also check that the release tag still points to the signed commit. A moved
tag cannot change what `--locked` installs.

A lock file from an older `mtpm` has no file hashes, so it always needs the
network. Run `mtpm install` once to refresh it. An older `mtpm` cannot read the
refreshed lock file.

## Going back to an earlier version

For one mod:

```sh
mtpm update you.hello-mod --to 0.1.0
```

For the whole server, restore your saved `motortown.toml` and `motortown.lock`
together, then:

```sh
mtpm install --locked
```

The old releases must still be on
GitHub, and their signing keys still valid.

## Mods from several authors

`mtpm` reads one keyring. To use mods from more authors, copy each author's entry
into the `keys` list of your own `keyring.json`. Set `revision` to the highest
`revision` of the files you copied from. [File format](trust.md#the-keyring-file)

With [jq](https://jqlang.org/), for two files:

```sh
jq -s '{revision: map(.revision) | max, keys: map(.keys) | add}' \
  first-author.json second-author.json > keyring.json
```

## Old copies of a mod

A mod can name plain UE4SS mods that it replaces. While UE4SS would still load one,
`mtpm` refuses to install, because the mod would run twice. It never changes the
old folders or `mods.txt` itself.

1. Stop the server.
2. Delete the old folder in `ue4ss/Mods/`. Or set `<Name> : 0` in `mods.txt` and
   delete `enabled.txt` in the folder.
3. Run the command again.

To run both on purpose, name the old one, then run `mtpm install`:

```toml
[dependencies."you.hello-mod"]
version = "0.1.0"
source = "github:you/hello-mod"
keep_replaced = ["HelloMod"]
```

`mtpm` also looks in the mod folders set in the `[Overrides]` section of
`UE4SS-settings.ini`. Those must be relative paths inside the server folder.

## Mod data

Mods save files in `mtmod/data/<mod-id>/`. `mtpm` creates the folder and never
changes or deletes what is in it, not even on `remove` or `uninstall`.

- The account that runs the game must be able to write there.
- It must be a real folder, not a symbolic link.
- To back up, stop the server and copy the folder: `cp -R mtmod/data backup`.
- To throw away the data of a removed mod, delete its folder.

## Passwords and API keys

`mtpm` can write a password into one of the server's JSON files, so that it is
not in `motortown.toml`.

```toml
[secrets]
"DedicatedServerConfig.json#/HostWebAPIServerApiKey" = "env:SERVER_API_KEY"
```

- Left: file in the server folder, `#`, then the path of the key in the JSON.
- Right: `env:NAME`, `file:/run/secrets/key` or, on Windows, `file:/C:/secrets/key`.

The value goes only into that JSON file. On Linux and macOS the file becomes
readable by its owner only. The value stays there after `uninstall`. A file that
a mod owns cannot be used.

## Virus scan results

For every mod, `mtpm` prints one line with the VirusTotal result and its link. The
result comes with the release, signed by the author. You need no VirusTotal key.

| Result | What `mtpm` does |
| --- | --- |
| no engine flags the mod | installs it |
| engines flag the mod | installs nothing, lists what they found |
| no scan result | installs nothing |

To install the mod anyway, open the link, then run the same command again with the
`--allow` from the message:

```sh
mtpm add https://github.com/you/hello-mod@0.1.0 --allow 5f0c...   # flagged
mtpm add https://github.com/you/hello-mod@0.1.0 --allow no-scan   # not scanned
```

`--allow` also works with `install` and `update ID --to`. `no-scan` covers all mods
that this one command installs. `--accept-finding` is the older name of `--allow`.

`mtpm` writes your decision to `motortown.toml`, for exactly this package:

```toml
[dependencies."you.hello-mod".security]
allow_unscanned = ["<SHA-256 of the package>"]
acknowledge_findings = ["<fingerprint>"]
```

After that, `install` and `install --locked` need no flag, also in
[containers and CI](containers.md#mods-that-are-flagged-or-not-scanned). A new
version is a new package and needs a new decision.

**From an older `mtpm`.** An unscanned mod in an existing lock file counts as
accepted, for exactly the package in the lock file. `mtpm` prints a line about it.
The next command without `--locked` writes the decision to `motortown.toml`.

**Your own lookup.** With a VirusTotal key, `mtpm` also asks VirusTotal itself and
uses the newer result: run `mtpm auth vt`, or set `MOTORTOWN_VT_API_KEY`.

## UE4SS

`mtpm` installs UE4SS 4.0.0, the official build, when a mod needs it. It turns off
the UE4SS consoles, key bindings and reload functions. Your other settings in
`UE4SS-settings.ini` and `mods.txt` stay.

- On a dedicated server, `version.dll` starts UE4SS. `mtpm` installs its own; do not
  delete it. Under Wine, `WINEDLLOVERRIDES` must include `version=n,b`.
- In a folder without `MotorTownServer-Win64-Shipping.exe`, `mtpm` installs the
  official `dwmapi.dll` instead. This is for the game client and is not tested.
- `mtpm` checks that the server can load UE4SS before it installs anything, and at
  every `install --locked`.
- Files of another UE4SS version must be moved away first.
- The built-in mods `CheatManagerEnablerMod`, `ConsoleCommandsMod`,
  `ConsoleEnablerMod` and `Keybinds` must be off.
- An old UE4SS may load through `xinput1_3.dll`. `mtpm` does not find it; delete it
  yourself. An old `version.dll` that `mtpm` did not install must be moved away.
- To avoid the download, use a local copy:

  ```sh
  export MTMOD_UE4SS_ARCHIVE=/path/to/UE4SS_v4.0.0.zip
  ```

## Private repositories

```sh
export MOTORTOWN_GITHUB_TOKEN=<token>
```

Or save it once with `mtpm auth github`. The token needs read
access to the repository's contents, and to Actions for commit builds.
