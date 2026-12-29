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

| Command | What it does | Needs keyring |
| --- | --- | --- |
| `init` | creates the settings file, for the current folder | no |
| `add URL@VERSION` | adds a mod to the settings file and installs it | yes |
| `install` | makes the server match the settings file | yes |
| `install --locked` | installs exactly what the lock file says | yes |
| `plan [--locked]` | shows what `install` would do, changes nothing | yes |
| `verify [--locked]` | checks signatures, files and settings, changes nothing | yes |
| `update --check`, `outdated` | list newer versions | yes |
| `update ID --to VERSION` | installs that version | yes |
| `remove ID` | removes a mod and what only it needed | yes |
| `doctor` | reports installed files that were changed, deleted or added | no |
| `uninstall` | removes all mods and UE4SS; keeps settings, mod data and files you changed | no |
| `prune [--profile]` | after `uninstall`: deletes the lock file; with `--profile` also the settings file | no |
| `security findings [--locked]` | shows [virus scan results](#virus-scan-results) | yes |
| `auth vt`, `auth github` | save a key in the system's password store; add `status` or `logout` | no |
| `trust rotate` | replaces the keyring, see [Keys and trust](trust.md) | no |

Options for all commands except `auth` and `trust`:

| Option | Default | Meaning |
| --- | --- | --- |
| `--file PATH` | `motortown.toml` | settings file |
| `--lockfile PATH` | settings file name with `.lock` | lock file |
| `--keyring PATH` | `MOTORTOWN_TRUST_KEYRING` | file with the authors' public keys |
| `--strict` | off | refuse mods not tested on your game build |
| `--non-interactive` | off | never ask, fail instead |
| `--vt-key-stdin` | off | read a VirusTotal key from standard input |

Options for `add`: `--feature NAME=true`, `--config KEY=VALUE` (`a.b=1` for nested
settings) and `--accept-finding FINGERPRINT`. All three can be repeated.

## Settings file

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
| `security.acknowledge_findings` | none | accepted scan results, for all mods |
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
| `security` | the two `security` fields above, for this mod only |
| `commit`, `asset` | pin a build from a commit, or a file name |

## Choosing a version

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

A lock file from an older `mtpm` has no file hashes, so it always needs the
network. Run `mtpm install` once to refresh it. An older `mtpm` cannot read the
refreshed lock file.

## Going back to an earlier version

For one mod: `mtpm update you.hello-mod --to 0.1.0`.

For the whole server: restore your saved `motortown.toml` and `motortown.lock`
together and run `mtpm install --locked`. The old releases must still be on
GitHub, and their signing keys still valid.

## Mods from several authors

`mtpm` reads one keyring. To use mods from more authors, copy each author's entry
into the `keys` list of your own `keyring.json`. Set `revision` to the highest
`revision` of the files you copied from. [File format](trust.md#the-keyring-file)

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
- To back up, stop the server and copy `mtmod/data`.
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

`mtpm` prints a VirusTotal link for every mod. If you give it a VirusTotal key, it
also fetches the report: run `mtpm auth vt`, or set `MOTORTOWN_VT_API_KEY`.

If a scanner reported something, `mtpm` asks you before installing. Without a
terminal it stops, and you accept a result by its fingerprint:

```toml
[dependencies."you.hello-mod".security]
acknowledge_findings = ["<fingerprint>"]
```

## UE4SS

`mtpm` installs UE4SS 4.0.0, the official build, when a mod needs it. It turns off
the UE4SS consoles, key bindings and reload functions. Your other settings in
`UE4SS-settings.ini` and `mods.txt` stay.

- Files of another UE4SS version must be moved away first.
- The built-in mods `CheatManagerEnablerMod`, `ConsoleCommandsMod`,
  `ConsoleEnablerMod` and `Keybinds` must be off.
- An old UE4SS may load through `version.dll` or `xinput1_3.dll` instead of
  `dwmapi.dll`. `mtpm` does not find those; delete them yourself.
- To avoid the download, set `MTMOD_UE4SS_ARCHIVE` to a local copy of
  `UE4SS_v4.0.0.zip`.

## Private repositories

Set `MOTORTOWN_GITHUB_TOKEN`, or run `mtpm auth github`. The token needs read
access to the repository's contents, and to Actions for commit builds.
