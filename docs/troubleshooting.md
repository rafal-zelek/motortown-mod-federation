# Troubleshooting

Search this page for a few words of your message. `…` stands for the part that differs.
A failed `mtpm` command leaves the installed mods as they were.

- [Finding and downloading](#finding-and-downloading)
- [Attestation and scan](#attestation-and-scan)
- [Settings, lock and files](#settings-lock-and-files)
- [UE4SS and the game folder](#ue4ss-and-the-game-folder)
- [The mod does not run](#the-mod-does-not-run)
- [Packing and publishing](#packing-and-publishing)
- [Reload](#reload)

## Finding and downloading

| Message | What to do |
| --- | --- |
| `source URL requires an exact SemVer, …` | end the address with `@latest` or a version |
| `no release matches "latest": package absent from release` | the mod has no final release; name a test version |
| `no release matches "1.2.3": …` | there is no such version. The mod's version can differ from the release tag |
| `GitHub release resource not found; …` | wrong address, or a private repository |
| `release has multiple matching packages; …` | add the package path: `…/owner/repository/path@latest` |
| `… the hourly GitHub request limit for … is used up` | wait until the time in the message, or set a [token](mtpm.md#github-token) |
| `GitHub HTTP status 401: the token … is invalid or expired. …` | replace the [token](mtpm.md#github-token), or remove it: unset `MOTORTOWN_GITHUB_TOKEN` or run `mtpm auth github logout`. Public mods need none |
| `GitHub HTTP status 403: access denied; …` | the token may not read this repository. Use another one, or none |

## Attestation and scan

| Message | What to do |
| --- | --- |
| `no GitHub attestation (release-manifest.sigstore.json), …` | the release was not made by the release workflow; ask the author for a new one. Authors: delete `mtmod-federation.zip` from the old release it names |
| `the attestation belongs to the repository "…", not "…"` | another repository released these files |
| `the attestation does not cover the file …`, `… does not match the size or SHA-256 …` | the files are not the attested ones. Do not use them; tell the author |
| `the release workflow was called at "…"; …` | author: call the workflow by a release tag and publish again |
| `the attestation was made in a private repository; …` | author: make the repository public and publish again |
| `cannot verify the attestation: … is unknown to …` | your Sigstore keys are old. Allow `tuf-repo-cdn.sigstore.dev`, or see [Sigstore keys](security-model.md#sigstore-keys) |
| `ignored the stored Sigstore trusted root: …` | somebody or something changed `.mtpm/sigstore/`. The command used Sigstore's own keys; find out who can write there |
| `the Sigstore root in … claims version …` | the same, but Sigstore's host gave an old list too. Delete that folder and try again |
| `… its name was taken over` | the locked repository was replaced by another with the same name. Do not update before you know why |
| `… is another repository than the one it was installed from (GitHub ID …)` | the same, for another version of the mod. If the author did move to a new repository, `mtpm remove` the mod and `add` it again |
| `… is flagged on VirusTotal`, `… has no VirusTotal scan result.` | read the report; to install anyway, run again with the [`--allow`](mtpm.md#virus-scan-results) in the message |
| `independent VirusTotal report required (…)` | you set `require_independent`: save a VirusTotal key, or remove it |

## Settings, lock and files

| Message | What to do |
| --- | --- |
| `open motortown.toml: file exists` | skip `init` |
| `… is already declared; use update --to …` | the mod is installed; change its version with `update` |
| `unknown feature "…" in …`, `validate config for …` | the mod has no such switch or setting, or the value is not allowed |
| `… compatibility unknown: target game build is unavailable` | a note. It stops you only with `--strict`: set `target.game_build`, or drop `--strict` |
| `… compatibility unknown: the mod was not tested with this client EXE, …` | a note. It stops you only with `--strict`: look for a newer version of the mod, or accept this one with [`--allow unknown-build`](mtpm.md#untested-game-client). `target.game_build` does not help if the mod lists client EXEs |
| `profile and lock disagree, …` | you edited `motortown.toml`: run `mtpm install` without `--locked` |
| `install --locked requires an existing lockfile` | run `mtpm install` |
| `written by an older mtpm, …` | run `mtpm install` once and keep the new lock file |
| `bundled runtime files or pinned UE4SS archive differ from lock: …` | the lock is from another `mtpm` version: run `mtpm install` once |
| `refusing to overwrite modified or unowned file "…"` | someone edited or added that file: move it away and run again |
| `refusing to overwrite modified setting "…" …` | undo the edit, and set the value in `motortown.toml` |
| `… may not write "…": it belongs to …` | the mod wants to change your settings, UE4SS or another mod. Do not use it; tell the author |
| `unsafe path "…"` | a file name in the mod does not work on Windows, or can mean another file there, such as `NAME~1`; tell the author |
| `secret environment variable is unavailable` | set the variable that `[secrets]` names |
| `target ownership belongs to profile "…"` | this folder was set up with another settings file: pass it with `--file` |
| `symlink at "…"` | use the real path of the folder |
| `… must be private and owned by the current user` | run as the owner of the folder; `chmod 700 .mtpm` |
| `uninstall owned packages before pruning metadata` | run `mtpm uninstall` first |

`mtpm doctor` lists changed files as `modified`, `missing` or `unowned`.

## UE4SS and the game folder

| Message | What to do |
| --- | --- |
| `found neither the game client … nor the dedicated server …` | go to the folder that contains `MotorTown/`, or pass `--target` |
| `the profile's [target] type is "…", but … holds the program of "…"` | fix `target.type` or `target.root` |
| `this mod is for target "…", but the profile's [target] type is "…"` | the mod does not run here |
| `existing … does not match pinned UE4SS 4.0.0; …` | move the other UE4SS away, for example the folder `Win64/ue4ss` |
| `runtime path … belongs to an unmanaged installation; …` | move away the file it names, for example an old `version.dll` |
| `the game EXE does not import …, so UE4SS would never load` | check that the game files are complete. If they are, the game changed: wait for a new `mtpm` |
| `UE4SS would load legacy standalone mods …` | disable the [old copy](mtpm.md#old-copies-of-a-mod) |
| `the shared runtime refuses the UE4SS built-in mod …` | set it to `0` in `mods.txt`, or delete its `enabled.txt` |
| `existing MTModHost registration … conflicts …` | set `MTModHost : 1` in `mods.txt` |

## The mod does not run

These need a running game and were not reproduced for this page. Start with
`mtpm doctor`, then read `MotorTown/Binaries/Win64/ue4ss/UE4SS.log`.

| Symptom | What to do |
| --- | --- |
| no `UE4SS.log` | under Wine or Proton set [`WINEDLLOVERRIDES`](mtpm.md#ue4ss) and restart |
| `cannot load ue4ss\UE4SS.dll (GetLastError …)` in `Win64/mtmod-loader.log` | `126`: a file is missing, run `mtpm install` |
| `AOB scans could not be completed` | UE4SS does not know this game version: wait for a new `mtpm` |
| `[MTModHost] mod … is inactive: …` | the mod failed; send the line to its author |
| the log says nothing about the mod | if `mtmod/runtime-index.json` does not list it, its recipe lacks `mod_loader` |

## Packing and publishing

| Message | What to do |
| --- | --- |
| `cannot determine checkout revision; …` | commit your files in Git, or pass `--commit` |
| `cannot infer GitHub repository …` | set `repository` under `[mod]` |
| `release output must be clean: …` | delete the old output folder or name another |
| `… contains a previous mtmod release` | delete the old `release` folder inside your mod |
| `entrypoints.lua: "…" must match a regular build input exactly` | fix the path; case counts |
| `creator recipe: strict mode: fields in the document are missing in the target struct` | the recipe has an unknown [field](recipe.md) |
| `mod.version: expected exact SemVer, …` | write `X.Y.Z` |
| `… differs from the published package; bump [mod].version` | the files changed: raise the version |
| `… compatibility contract changed (…), requires version … or higher; …` | raise the version to at least that |
| `verify release before publishing: …` | the bundle is not attested or was changed; use the release workflow |
| `Releases run only from a manual dispatch on the default branch …` | start the workflow by hand on the default branch |
| `This workflow was called as …` | name a release tag after `@` |
| `This repository is …` | only public repositories can release |
| `GitHub Release … must already exist and be published` | set `create-release: true`, or publish the release first |
| `the package is published, but the notes or latest setting … could not be updated; …` | run `publish` again, or re-run the failed job |

## Reload

| Message | What to do |
| --- | --- |
| `reload requires [runtime] hot_reload = true …` | run it in the game or server folder; or turn hot reload on, run `mtpm install`, restart |
| `reload acknowledgement unavailable; …` | the server did not answer: is it running? Try `--timeout 30s` |
| `restart required: …` | stop the game, run `mtpm install`, start it. [When](hot-reload.md#when-you-must-restart) |
| `refusing to overwrite modified or unowned file …` | someone edited the file in the game folder: move it away and reload |
| `runtime refused reload: …` | the new code failed, the old code still runs. The rest is the error |
| `… exact mod id is not active` | wrong id, or the mod did not start. See `mtmod/runtime-index.json` |
