# Troubleshooting

Search this page for a few words of the message you got. Each one has a cause and a
fix. `...` stands for the part that differs.

- [Installing](#installing)
- [Files and settings that were changed](#files-and-settings-that-were-changed)
- [UE4SS and old mods](#ue4ss-and-old-mods)
- [The mod does not run](#the-mod-does-not-run)
- [Packing and publishing](#packing-and-publishing)
- [Reloading](#reloading)

When `mtpm` stops with one of these errors, the installed mods stay as they were.

Run the commands in the server folder.

## Installing

### `source URL requires an exact SemVer...`

The address has no version.

```sh
mtpm add https://github.com/you/hello-mod@latest
```

### `no release matches "latest"`

There is no final release yet. Install a test release by its number.

```sh
mtpm add https://github.com/you/hello-mod@0.1.0-rc.1
```

### `no release matches "..."`

That version does not exist. Look at the mod's releases page, or take the newest.

```sh
mtpm add https://github.com/you/hello-mod@latest
```

### `no GitHub attestation (release-manifest.sigstore.json)`

The release was not made by the current release workflow, so `mtpm` cannot know who made
it. Ask the author to publish a new release. For authors: publishing stops with the same
message until you delete `mtmod-federation.zip` from the old release that it names.

```sh
gh release delete-asset v0.1.0 mtmod-federation.zip
```

### `the attestation belongs to the repository "...", not "..."`

These files were released by someone else. Use the address of the first repository, if
you trust it. The repository may also have a new name; then its old releases still belong
to the old one.

### `the attestation does not cover the file`, `does not match the size or SHA-256`

The files in the release are not the ones that GitHub attested. Do not install them.
Try again once, in case the download was damaged, then tell the author.

### `the release workflow was called at "..."`

The author has to call the workflow by a [release tag of Federation](github-actions.md#attestation)
and publish again.

### `the attestation was made in a private repository`

`mtpm` installs only from public repositories. The author has to make the repository
public and publish again.

### `cannot verify the attestation: ... is unknown to ...`

Sigstore has new keys that your `mtpm` does not know. If the message says that the
trusted root could not be refreshed, allow HTTPS access to `tuf-repo-cdn.sigstore.dev` and
try again. With `--locked`, run this once:

```sh
mtpm install
```

If this server cannot do either, [copy the file](trust.md#when-githubs-signing-keys-change)
or update `mtpm`.

### `its name was taken over`

The repository in your lock file was deleted, and someone made a new one with the same
name. Do not update. If the author did it, remove the mod and add it again.

```sh
mtpm remove you.hello-mod
mtpm add https://github.com/you/hello-mod@latest
```

### `... is already declared`

The mod is already installed. Change its version instead.

```sh
mtpm update you.hello-mod --to 0.2.0
```

### `release has multiple matching packages`

The release holds several mods. Add the path of the one you want.

```sh
mtpm add https://github.com/owner/repository/path@latest
```

### `unknown feature "..."`

The mod has no such switch. Check the spelling on the mod's page.

```sh
mtpm add https://github.com/you/hello-mod@latest --feature count_starts=true
```

### `validate config for ...`

A setting has a wrong name, type or value. The next line says which. Correct it in
the command or in `motortown.toml`.

```sh
mtpm add https://github.com/you/hello-mod@latest --config interval_seconds=30
```

### `compatibility unknown: ...`

Only a note, unless you use `--strict`. To get rid of it, put your game build in
`motortown.toml`:

```toml
[target]
game_build = "0.7.21-B1194"
```

If the mod does not list your build, leave out `--strict`.

### `... is flagged on VirusTotal`

Virus scanners reported something. Open the link in the message and ask the author
about it. If you accept the result, run the same command again with the `--allow`
from the message.

```sh
mtpm add https://github.com/you/hello-mod@0.1.0 --allow <fingerprint>
```

### `... has no VirusTotal scan result`

The author did not have the mod scanned. Look it up with the link in the message, or
download the mod and upload it to VirusTotal yourself. If you want it without a scan:

```sh
mtpm add https://github.com/you/hello-mod@0.1.0 --allow no-scan
```

If `install --locked` shows this or the message above, `motortown.toml` does not hold
your decision for this version. Run `mtpm install --allow ...` as the message says,
and deploy the new `motortown.toml` and `motortown.lock` together.

### `--allow records a decision in the settings file`

Leave out `--locked` or `--check`.

```sh
mtpm install --allow no-scan
```

### `independent VirusTotal report required`

You set `require_independent`, and there is no report. Save a VirusTotal key, or
remove the setting.

```sh
mtpm auth vt
```

### `symlink at "..."`

The path of the server folder goes through a symbolic link. Go to the real folder.

```sh
cd "$(pwd -P)"
```

If `target.root` in `motortown.toml` is a full path, write the real one there.

### `... must be private and owned by the current user`

Run `mtpm` as the user who owns the folder, and keep others out.

```sh
chmod 700 .mtpm
```

### `target ownership belongs to profile "..."`

This server was set up with another settings file. Use the one in the message.

```sh
mtpm install --file /path/from/the/message/motortown.toml
```

### `the hourly GitHub request limit for this network address is used up`

GitHub counts the requests of everyone who shares your address. Wait until the time
in the message, or use a token. Any valid token works for public repositories; it
needs no extra permissions.

```sh
export MOTORTOWN_GITHUB_TOKEN=<token>
```

`mtpm install --locked` does not use up this limit except for mods pinned to a
commit.

### `GitHub HTTP status ...: access denied`

The token is wrong or has expired. Use [another one](mtpm.md#github-token), or none.

```sh
unset MOTORTOWN_GITHUB_TOKEN
```

### `GitHub release resource not found`

The address is wrong, the release was deleted, or the repository is private. Private
repositories are not supported.

### `open motortown.toml: file exists`

The settings file is already there. Skip `init` and go on.

```sh
mtpm add https://github.com/you/hello-mod@latest
```

## Files and settings that were changed

`mtpm doctor` lists all such files as `modified`, `missing` or `unowned`.

### `profile and lock disagree`

You edited `motortown.toml`. Install once without `--locked`.

```sh
mtpm install
```

### `install --locked requires an existing lockfile`

There is no `motortown.lock` yet.

```sh
mtpm install
```

### `written by an older mtpm`

The lock file is from the time when authors had signing keys. Write a new one and keep
it.

```sh
mtpm install
```

If the author has not published an attested release yet, this stops with
`no GitHub attestation`.

### `refusing to overwrite modified or unowned file "..."`

Someone edited or added that file. Move it away and install again.

```sh
mv mtmod/mods/you.hello-mod/Scripts/main.lua ~/my-main.lua
mtpm install --locked
```

### `refusing to overwrite modified setting "..."`

Someone edited a file that `mtpm` writes, such as `mtmod/config/you.hello-mod.json`.
Undo that edit, and make the change in `motortown.toml`:

```toml
[dependencies."you.hello-mod".config]
interval_seconds = 30
```

Then run `mtpm install`.

### `uninstall owned packages before pruning metadata`

```sh
mtpm uninstall
mtpm prune
```

## UE4SS and old mods

### `existing ... does not match pinned UE4SS 4.0.0`

Another UE4SS version is installed. Move it away and run your command again. Do the
same with an old `version.dll` or `dwmapi.dll` in `Win64`.

```sh
mkdir -p ue4ss-old
mv MotorTown/Binaries/Win64/ue4ss ue4ss-old/
```

### `runtime path ... belongs to an unmanaged installation`

The same cause as the one above. Move away the file that the message names, for
example an old `version.dll`:

```sh
mkdir -p ue4ss-old
mv MotorTown/Binaries/Win64/version.dll ue4ss-old/
```

### `the game EXE does not import version.dll, so UE4SS would never load`

This server program cannot load UE4SS. Check that the game files are complete. If
they are, a game update changed the program: wait for a new `mtpm`.

With `dwmapi.dll` in the message, the same is true of the game client. Please report
it: nobody has confirmed yet that the client can be started this way.

### `this mod is for target "client", but the profile's [target] type is "dedicated"`

The mod does not run in this program. A mod for players cannot go on a server, and
the other way round. Only the mod's author can add a target.

### `the profile's [target] type is "client", but ... holds the program of "dedicated"`

The folder and the settings file do not fit together. For a server folder, set this
in `motortown.toml`; for the game folder, `"client"`:

```toml
[target]
type = "dedicated"
```

If the message says that the folder `has no` client program, `target.root` points to
the wrong folder.

### `found neither the game client ... nor the dedicated server`

You ran `mtpm init` in the wrong folder. Go to the one that contains `MotorTown/`, or
say what the folder is for:

```sh
mtpm init --target dedicated
```

### `expected the UE4SS signature ... to match once`

UE4SS would stop on this game version. Wait for a new `mtpm`.

### `bundled runtime files or pinned UE4SS archive differ from lock`

The lock file is from another `mtpm` version. Run this once in the server folder, and
keep the new lock file:

```sh
mtpm install
```

### `UE4SS would load legacy standalone mods`

An old copy of the mod is still on, and it would run twice. Move it away.

```sh
mv MotorTown/Binaries/Win64/ue4ss/Mods/HelloMod ~/HelloMod-old
```

Or [keep both](mtpm.md#old-copies-of-a-mod).

### `the shared runtime refuses the UE4SS built-in mod ...`

Turn that mod off. If the message names `mods.txt`, set it to `0` there:

```text
Keybinds : 0
```

If the message names `enabled.txt`, delete that file:

```sh
rm MotorTown/Binaries/Win64/ue4ss/Mods/Keybinds/enabled.txt
```

### `existing MTModHost registration in ... conflicts`

`mods.txt` turns off the host that starts all mods. Set it to `1`:

```text
MTModHost : 1
```

## The mod does not run

Run `mtpm doctor`, then look in `MotorTown/Binaries/Win64/ue4ss/UE4SS.log`.

### There is no `UE4SS.log`

UE4SS did not start. Under Wine or Proton, set this for the server and restart it.

```sh
export WINEDLLOVERRIDES="version=n,b"
```

If it already has a value, add `;version=n,b` to the end. With an `mtpm` that
installed `dwmapi.dll` on the server, UE4SS never starts: update `mtpm` and run
`mtpm install`.

### `cannot load ue4ss\UE4SS.dll (GetLastError ...)`

This is in `MotorTown/Binaries/Win64/mtmod-loader.log`. With `126`, the file is
missing: run `mtpm install`. With another number, Windows or Wine refused the file.

### `AOB scans could not be completed`

UE4SS does not know this game version, so it stopped. The full lines are:

```text
Fatal Error: AOB scans could not be completed because of the following reasons:
Was unable to find AOB for 'GUObjectArray' via Lua script
```

If the second line ends with `via Lua script`, delete the old file and restart:

```sh
rm MotorTown/Binaries/Win64/ue4ss/UE4SS_Signatures/GUObjectArray.lua
```

An old `mtpm` installed that file; a new one removes it with `mtpm install`.
Otherwise, wait for a new `mtpm`.

### `[MTModHost] mod ... is inactive: ...`

The mod failed to start. Send the whole line to the mod's author. If you are the
author, see [Errors](lua-api.md#errors).

### The log says nothing about the mod

Check if the mod is in the list of mods to start.

```sh
cat mtmod/runtime-index.json
```

If it is missing, its recipe has no `mod_loader`. The author must add this and
publish again:

```toml
[compatibility]
mod_loader = "1.x"
```

## Packing and publishing

### `verify release before publishing: ...`

`mtmod publish` found a missing or wrong attestation, or a changed file, and uploaded
nothing. Let the [release workflow](github-actions.md) make the release.

### `cannot determine checkout revision`

The folder is not a Git repository, or has no commit.

```sh
git init -b main && git add . && git commit -m "First version"
```

### `cannot infer GitHub repository`

Name it in the recipe:

```toml
[mod]
repository = "you/hello-mod"
```

### `release output must be clean`

The output folder has files from an earlier run.

```sh
rm -r dist
```

### `contains a previous mtmod release`

There is an old `release` folder inside your mod's files.

```sh
rm -r mod/release
```

### `... must match a regular build input exactly`

The path in the recipe is wrong. Upper and lower case count.

```toml
[entrypoints]
lua = "Scripts/main.lua"
```

### `strict mode: fields in the document are missing in the target struct`

The recipe has a field that does not exist. Compare it with the
[recipe reference](recipe.md).

### `expected exact SemVer`

Write three numbers.

```toml
[mod]
version = "0.1.0"
```

### `--tag must be v followed by an exact SemVer`

```sh
mtmod bundle ./mod --tag v0.1.0-rc.1 --output dist
```

### `... bump [mod].version`

The files changed, but the version did not. Raise it in the recipe.

```toml
[mod]
version = "0.2.0"
```

### `compatibility contract changed`

You changed `[compatibility]`. Set at least the version in the message.

```toml
[mod]
version = "0.2.0"
```

### `Releases run only from a manual dispatch on the default branch`

Start the workflow by hand, on the default branch.

```sh
gh workflow run release.yml -f tag=v0.1.0-rc.1
```

### `This workflow was called as ...`

Name a release tag of Federation after `@`, not a branch or a commit.

```yaml
uses: rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml@v0.0.1-rc.7
```

### `This repository is private`

Mods can be released only from public repositories.

```sh
gh repo edit you/hello-mod --visibility public --accept-visibility-change-consequences
```

### `GitHub Release ... must already exist and be published`

Let the workflow create the release:

```yaml
with:
  create-release: true
```

Or publish that release first.

### `the VirusTotal line is missing from the notes`

The mod is published, only its release notes are not complete. Run `publish` again, or
re-run the failed job.

```sh
mtmod publish dist --to github --create-release
```

## Reloading

### `reload requires [runtime] hot_reload = true`

You are not in the server folder, or reload is off. To turn it on, edit
`motortown.toml`:

```toml
[runtime]
hot_reload = true
```

Then run `mtpm install` and restart the server.

### `reload acknowledgement unavailable`

The server did not answer. Start it, or restart it if you have just turned reload on.
For a slow server, wait longer:

```sh
mtmod reload you.hello-mod --timeout 30s
```

### `runtime refused reload: ...`

The new code failed, and the old code still runs. The rest of the message is the
error. Correct the file and reload again.

```sh
mtmod reload you.hello-mod
```

### `exact mod id is not active`

The mod did not start, or the name is wrong. These are the names:

```sh
cat mtmod/runtime-index.json
```

If the name is right, find out [why it did not start](#the-mod-does-not-run) and
restart the server.
