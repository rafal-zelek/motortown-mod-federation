# Troubleshooting

Search this page for a few words of the message you got.

- [Installing](#installing)
- [Files and settings that were changed](#files-and-settings-that-were-changed)
- [UE4SS and old mods](#ue4ss-and-old-mods)
- [The mod does not run](#the-mod-does-not-run)
- [Packing and publishing](#packing-and-publishing)
- [Reloading](#reloading)

When `mtpm` stops with one of these errors, the installed mods stay as they were.

## Installing

| Message | What to do |
| --- | --- |
| `trusted release source is required` | Add `--keyring keyring.json`. |
| `source URL requires an exact SemVer...` | Add a version to the address: `@latest` or `@0.1.0`. |
| `no signed release matches "latest"` | There is no final release yet. Install a test release by its number, such as `@0.1.0-rc.1`. |
| `no signed release matches "..."` | That version does not exist. Check the mod's releases page. |
| `unknown signing key for ...` | The keyring has no key for this mod, or the author has a new key. Download the author's `keyring.json` again. |
| `release signing key is revoked`, `... has expired` | Run `mtpm install` without `--locked`. If it still fails, the author must publish again. [More](trust.md#installing-after-a-key-was-revoked) |
| `trust policy revision N is below ...` | Your keyring is older than one used before. Get the newest. |
| `... is already declared` | The mod is installed. Use `mtpm update ID --to VERSION`, or edit `motortown.toml` and run `mtpm install`. |
| `release has multiple matching packages` | Add the mod's path: `https://github.com/owner/repository/path@latest`. |
| `unknown feature "..."` | The mod has no such switch. Check the spelling. |
| `validate config for ...` | A setting has a wrong name, type or value. The next line says which. |
| `compatibility unknown: ...` | Only a note. It stops the install with `--strict`; then set `target.game_build`, or leave `--strict` out. |
| `finding ... requires ...` | A virus scanner reported something. [Decide and accept it](mtpm.md#virus-scan-results), or do not install. |
| `independent VirusTotal report required` | You set `require_independent`. Run `mtpm auth vt`, or remove the setting. |
| `symlink at "..."` | The server path goes through a symbolic link. Use the real path, from `pwd -P`. |
| `... must be private and owned by the current user` | Run `mtpm` as the user who owns the `.mtpm` folder, and allow no one else in: `chmod 700 .mtpm`. |
| `target ownership belongs to profile "..."` | This server was set up with another settings file. Use that one. |
| `GitHub HTTP status 403` | Private repository, or too many requests. Set `MOTORTOWN_GITHUB_TOKEN`. |
| `GitHub release resource not found` | The address is wrong, or the repository is private. For a private one, set `MOTORTOWN_GITHUB_TOKEN`. |
| `open motortown.toml: file exists` | The settings file is already there. Skip `init`. |

## Files and settings that were changed

| Message | What to do |
| --- | --- |
| `profile and lock disagree` | You edited `motortown.toml`. Run `mtpm install` without `--locked`. |
| `install --locked requires an existing lockfile` | Run `mtpm install` once without `--locked`. |
| `Offline starts are off for this lock` | Run `mtpm install` once without `--locked` and keep the new lock file. |
| `refusing to overwrite modified or unowned file "..."` | Someone edited or added that file. Copy it elsewhere if you need it, delete it, and run the command again. |
| `refusing to overwrite modified setting "..."` | Someone edited a file that `mtpm` writes. Undo that edit and set the value in `motortown.toml`. |
| `uninstall owned packages before pruning metadata` | Run `mtpm uninstall` first. |

`mtpm doctor` lists all such files: `modified`, `missing` or `unowned`.

## UE4SS and old mods

| Message | What to do |
| --- | --- |
| `existing ... does not match pinned UE4SS 4.0.0` | Another UE4SS version is installed. Move `dwmapi.dll` and the `ue4ss` folder away from `MotorTown/Binaries/Win64`, and run the command again. |
| `runtime path ... belongs to an unmanaged installation` | The same: move those files away. |
| `UE4SS would load legacy standalone mods` | An old copy of the mod is still on. [Turn it off](mtpm.md#old-copies-of-a-mod). |
| `the shared runtime refuses the UE4SS built-in mod ...` | Do what the message says: set it to `0` in `mods.txt`, or delete the named `enabled.txt`. |
| `existing MTModHost registration ... conflicts` | Set `MTModHost : 1` in `mods.txt`. |

## The mod does not run

Look in `UE4SS.log`.

| What you see | What to do |
| --- | --- |
| no `UE4SS.log` | UE4SS did not start. Under Wine, set `WINEDLLOVERRIDES="dwmapi=n,b"` and restart. |
| `[MTModHost] mod ... is inactive: ...` | The mod failed to start. Send the line to its author. |
| nothing about the mod | Check `mtmod/runtime-index.json`. If the mod is not listed, its recipe has no `mod_loader`. The author must [add it](recipe.md#compatibility). |

## Packing and publishing

| Message | What to do |
| --- | --- |
| `bundle signing requires a key` | Set `MTMOD_SIGNING_KEY_FILE`, or add `--unsigned` to try it out. |
| `signing key ... is not a currently active key` | The private key and `keyring.json` do not belong together. |
| `no currently active signing key for ...` | `repository` differs between the recipe and `keyring.json`. |
| `cannot determine checkout revision` | Run `git init` and make a commit. |
| `cannot infer GitHub repository` | Set `repository` in the recipe. |
| `release output must be clean` | Delete the output folder, or choose another with `--output`. |
| `contains a previous mtmod release` | Delete the `release` folder inside your mod's files. |
| `... must match a regular build input exactly` | The path in `[entrypoints]` is wrong. Upper and lower case count. |
| `strict mode: fields in the document are missing in the target struct` | The recipe has a field that does not exist. Compare with the [recipe reference](recipe.md). |
| `expected exact SemVer` | Write the version as `X.Y.Z`. |
| `--tag must be v followed by an exact SemVer` | Write the tag as `v0.1.0` or `v0.1.0-rc.1`. |
| `bump [mod].version` | Raise `version` in the recipe. |
| `compatibility contract changed` | You changed `[compatibility]`. Use at least the version in the message. |
| `Algorithm ed25519 not found` | macOS has its own `openssl`, which cannot do this. Run `brew install openssl` and put it first on your `PATH`. |
| `Releases run only from a manual dispatch on the default branch` | Start the workflow by hand, on the default branch. |
| `No signing key. Pass the signing-key secret` | Add the secret `MTMOD_SIGNING_KEY_PEM` to the repository. |
| `GitHub Release ... must already exist and be published` | Set `create-release: true`, or publish that release first. |

## Reloading

| Message | What to do |
| --- | --- |
| `reload requires [runtime] hot_reload = true` | Set it, run `mtpm install` and restart the server. Also check that you are in the server folder. |
| `reload acknowledgement unavailable` | The server did not answer. Is it running? Did it restart after you turned reload on? |
| `runtime refused reload: ...` | The new code failed, and the old code still runs. The rest of the message is the error. |
| `exact mod id is not active` | The mod did not start, or the name is wrong. Fix it and restart the server. |
