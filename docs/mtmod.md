# mtmod reference

`mtmod` packs, signs and publishes mods. The [release workflow](github-actions.md)
runs it for you, so you need it only to do these steps yourself.

- [Commands](#commands)
- [Pack a mod](#pack-a-mod)
- [Signing key](#signing-key)
- [Versions and tags](#versions-and-tags)
- [Compare with the previous release](#compare-with-the-previous-release)
- [Publish without the workflow](#publish-without-the-workflow)
- [VirusTotal](#virustotal)
- [Work offline or in a container](#work-offline-or-in-a-container)
- [Older formats](#older-formats)

## Commands

| Command | What it does |
| --- | --- |
| `bundle DIR` | packs and signs a mod |
| `publish DIR --to github` | uploads a signed bundle to a GitHub release |
| `reload ID` | reloads a mod on a test server, see [Lua API](lua-api.md#reload-while-you-develop) |
| `release init` | writes a new recipe; add `mod_loader = "1.x"` to it, see [Recipe](recipe.md#compatibility) |
| `release verify` | checks a bundle's signature and files |
| `release inspect` | prints a bundle's file list |
| `release baseline` | downloads and checks the previous release |
| `release diff` | compares two signed releases |
| `release validate`, `build`, `sign`, `attest`, `ack`, `registry-entry` | single steps of `bundle`, for unusual setups |
| `compatibility check` | checks a package against a game build or an older package |
| `init`, `validate`, `pack` | for the [older formats](#older-formats) |

`mtmod COMMAND --help` lists the options.

## Pack a mod

```sh
mtmod bundle ./mod --unsigned --output dist
```

- Run it where `creator-release.toml` is, in a Git repository with at least one
  commit.
- The output folder must be new or empty. The default is `release` inside the
  packed folder.
- `--unsigned` is for trying it out. `mtpm` does not install unsigned mods.

The output:

| File | What it is |
| --- | --- |
| `dedicated.zip` | the mod |
| `release-manifest.json` | list of all files with their hashes; this is what gets signed |
| `release-manifest.sig` | the signature, only in a signed bundle |
| `sbom.spdx.json`, `provenance.json` | what is inside and which commit it came from |
| `registry-entry.json`, `SHA256SUMS` | index entry and checksums |

Set `SOURCE_DATE_EPOCH` to control the timestamps in the ZIP.

## Signing key

`bundle` needs the private key in one of these:

| Where | How |
| --- | --- |
| a file | `--key-file PATH` or `MTMOD_SIGNING_KEY_FILE` |
| a variable | `MTMOD_SIGNING_KEY_PEM`, with the content of the file |

It must be an Ed25519 key: a PEM file without a password, or the 32 raw bytes.
[How to make one](authors.md#set-up-publishing-once)

The matching public key must be in the keyring. `mtmod` looks for it in this
order: `--keyring PATH`, `MTMOD_TRUSTED_KEYRING`, `keyring.json` next to the
recipe. [About keys](trust.md)

## Versions and tags

`version` in the recipe is always `X.Y.Z`. The tag decides what kind of release it
is.

| Option | Release | Mod version, for `version = "0.1.0"` |
| --- | --- | --- |
| none | final, tag `v0.1.0` | `0.1.0` |
| `--tag v0.1.0-rc.1` | test release | `0.1.0-rc.1` |
| `--tag v0.1.0` | final | `0.1.0` |
| `--snapshot` | none, for CI | `0.1.0-snapshot.g<commit>` |

The number in the tag may differ from the recipe, for example if the mod ships as
part of a bigger product.

To turn a published test release into the final one, with the same files:

```sh
mtmod bundle --from-candidate v0.1.0-rc.1 --tag v0.1.0 --output dist
```

Check out the commit of the test release first. The recipe must be committed.

## Compare with the previous release

`--previous-release auto` downloads the last release and compares.

- Changed files under an existing version are refused. Raise `version`.
- A mod that did not change keeps its version and its exact files, also in a new
  test release.
- The first release has nothing to compare with, and that is fine.

Give a folder instead of `auto` to compare with a local copy. `release baseline
--output previous` makes one. A private repository needs `MOTORTOWN_GITHUB_TOKEN`
with read access.

## Publish without the workflow

```sh
mtmod bundle ./mod --previous-release auto --output dist
mtmod publish dist --to github --create-release
```

Set `MTMOD_SIGNING_KEY_FILE` first, and `GH_TOKEN` with write access to the
repository's contents. The commit must be on GitHub.

- `--create-release` makes the tag and the release. Without it the release must
  already exist, with its tag on the same commit.
- If it fails halfway, run `publish` again with the same `dist`.
- `publish` uploads one file, `mtmod-federation.zip`.

## VirusTotal

If `mtmod` finds a VirusTotal key, in `MOTORTOWN_VT_API_KEY` or the system's
password store, **`bundle` uploads your mod** unless VirusTotal already has it.
Uploads cannot be undone.

| Option | Effect |
| --- | --- |
| none | scan if there is a key, otherwise skip |
| `--vt lookup-only` | ask by hash, never upload |
| `--vt required` | scan, and fail if there is no key or the scan request fails |
| `--vt off` | do nothing |

The release workflow uses `off`, or `lookup-only` if you ask for it.

## Work offline or in a container

`bundle` needs no network without `--previous-release auto` and with `--vt off`.
Outside a Git checkout, add `--commit <full SHA>`.

```sh
docker run --rm --network none --user "$(id -u):$(id -g)" -v "$PWD:/work" \
  ghcr.io/rafal-zelek/motortown-mod-federation/mtmod:v0.0.1-rc.3 \
  bundle ./mod --unsigned --vt off --output dist
```

For real releases, pin the image by digest. See
[Containers](containers.md#images).

## Older formats

New mods should use a `[mod]` recipe. Two older formats still work.

**`motortown/creator/v1` with `[release]` and `[[packages]]`.** For several
packages in one release, packages that depend on each other, or files installed
elsewhere. `mtmod release init --target DIR --repository OWNER/REPO --package-id ID`
writes one. It also accepts `[bundle] sign`, `[bundle] vt` and
`[signing] keyring`, which a `[mod]` recipe does not.

**`motortown/release/v1`.** Lists finished packages, each with its own `mod.toml`.
The [test fixture](../tests/e2e/testdata/inert-mod/creator-release.toml) shows its
shape.

`mtmod pack` builds a single package ZIP. Folders and files that start with `#!`
become executable. Mark others with `--executable bin/tool`, or with
`executables = ["bin/tool"]` under `[[artifacts]]`.
