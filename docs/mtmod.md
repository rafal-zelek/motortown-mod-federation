# mtmod reference

`mtmod` packs and publishes mods. The [release workflow](github-actions.md)
runs it for you, so you need it only to do these steps yourself.

- [Commands](#commands)
- [Pack a mod](#pack-a-mod)
- [Versions and tags](#versions-and-tags)
- [Compare with the previous release](#compare-with-the-previous-release)
- [Publish](#publish-1)
- [VirusTotal](#virustotal)
- [Work offline or in a container](#work-offline-or-in-a-container)
- [Older formats](#older-formats)

## Commands

| Command | What it does |
| --- | --- |
| [`bundle`](#bundle) | packs a mod |
| [`publish`](#publish) | uploads an attested bundle to GitHub |
| [`catalog`](#catalog) | writes and checks the mod catalog |
| [`reload`](#reload) | reloads a mod on a test server |
| [`release init`](#release-init) | writes a new recipe |
| [`release verify`](#release-verify) | checks the files of a bundle |
| [`release inspect`](#release-inspect) | shows what is in a bundle |
| [`release baseline`](#release-baseline) | downloads the previous release |
| [`release diff`](#release-diff) | compares two releases |
| [`compatibility check`](#compatibility-check) | compares `[compatibility]` of two versions |
| [`release validate`, `build`](#single-steps) | the steps of `bundle`, one at a time |
| [`init`, `validate`, `pack`](#single-packages) | for the [older formats](#older-formats) |

`mtmod COMMAND --help` lists the options.

### `bundle`

```sh
mtmod bundle ./mod --output dist
```

```text
vt_status=skipped_no_credentials
/home/you/hello-mod/dist/release-manifest.json
```

[More](#pack-a-mod)

### `publish`

Uploads the output of `bundle`. Needs `GH_TOKEN`.
[More](#publish-1)

```sh
mtmod publish dist --to github --create-release
```

```text
published v0.1.0 mtmod-federation.zip sha256:<hash>
```

### `catalog`

Writes the release from your recipe into `mtmod-catalog.json`, the file a
player's launcher shows your client mods from. With `--check` it only verifies
the file. [Mod catalog](catalog.md)

```sh
mtmod catalog
mtmod catalog --check
```

### `reload`

Run it in the server folder. Needs `hot_reload = true`.
[More](lua-api.md#reload-while-you-develop)

```sh
mtmod reload you.hello-mod
```

```text
you.hello-mod reloaded
```

### `release init`

Writes `creator-release.toml`. Copying the
[example mod](../examples/hello-mod/README.md) is easier.

```sh
mtmod release init --package-id you.hello-mod --repository you/hello-mod --lua Scripts/main.lua
```

```text
Created creator-release.toml. Put finished files in dist/ and run mtmod bundle ./dist ...
```

For a mod that runs in the game itself, add `--target client`. For both, use
`--target dedicated,client`.

Then add this to the file, or the mod never starts:

```toml
[compatibility]
mod_loader = "1.x"
```

### `release verify`

Compares the files with `release-manifest.json`. It does not check the attestation;
[`publish`](#publish-1) does.

```sh
mtmod release verify --directory dist
```

```text
PASS https://github.com/you/hello-mod v0.1.0 (1 packages)
```

### `release inspect`

Does not check the files.

```sh
mtmod release inspect --directory dist
```

```text
{
  "schema": 1,
  "release": "0.1.0",
  "repository": "https://github.com/you/hello-mod",
  "tag": "v0.1.0",
...
```

### `release baseline`

Downloads the last release before the version in your recipe and
checks its files and attestation. The folder must not exist yet.

```sh
mtmod release baseline --output previous
```

```text
Verified previous release v0.1.0 in previous
```

For a first release it prints `No earlier published release`.

### `release diff`

```sh
mtmod release diff --old previous/release-manifest.json --new dist/release-manifest.json
```

```text
{
  "old": "0.1.0",
  "new": "0.2.0",
  "packages": [
    {
      "packageId": "you.hello-mod",
      "previousVersion": "0.1.0",
      "candidateVersion": "0.2.0",
      "archiveChanged": true,
...
```

### `compatibility check`

Tells you if a change to `[compatibility]` needs a higher version. It reads the
`mod.toml` files inside two `dedicated.zip` files.

```sh
unzip -p previous/dedicated.zip mod.toml > old.toml
unzip -p dist/dedicated.zip mod.toml > new.toml
mtmod compatibility check new.toml --previous old.toml
```

```text
{
  "PreviousSHA256": "1c3a...",
  "CandidateSHA256": "1c3a...",
  "ChangedFields": null,
  "RequiredVersion": ""
}
```

An empty `RequiredVersion` means that any version is fine.

### Single steps

`bundle` does all of these. Use them only if your build has to do something in
between.

```sh
mtmod release validate --input mod
mtmod release build --input mod --output dist
```

The first prints `v0.1.0 release valid (1 assets)`, the second the path of
`release-manifest.json`.

`release registry-entry --directory dist` prints the index entry.
`release attest --virustotal --directory dist` adds a VirusTotal report, and
`release ack` adds your comment on one of its findings. Both work only before the
release is attested.

### Single packages

For the [older formats](#older-formats) only.

```sh
mtmod init --package-id you.hello-mod --directory package
mtmod validate package/mod.toml
mtmod pack --manifest package/mod.toml --root package --output hello-mod.zip
```

```text
package/mod.toml
you.hello-mod@0.1.0 valid
<hash>  hello-mod.zip
```

## Pack a mod

```sh
mtmod bundle ./mod --output dist
```

- Run it where `creator-release.toml` is, in a Git repository with at least one
  commit.
- The output folder must be new or empty. The default is `release` inside the
  packed folder.
- `mtpm` does not install this bundle, because it has no attestation.

The output:

| File | What it is |
| --- | --- |
| `dedicated.zip` | the mod |
| `release-manifest.json` | list of all files with their hashes; this is what gets attested |
| `release-manifest.sigstore.json` | the [attestation](trust.md); the release workflow adds it |
| `sbom.spdx.json`, `provenance.json` | what is inside and which commit it came from |
| `registry-entry.json`, `SHA256SUMS` | index entry and checksums |

Set `SOURCE_DATE_EPOCH` to a Unix time to choose the timestamps in the ZIP.

## Versions and tags

`version` in the recipe is always `X.Y.Z`. The tag decides what kind of release it
is.

| Option | Release | Mod version, for `version = "0.1.0"` |
| --- | --- | --- |
| none | final, tag `v0.1.0` | `0.1.0` |
| `--tag v0.1.0-rc.1` | test release | `0.1.0-rc.1` |
| `--tag v0.1.0` | final | `0.1.0` |
| `--snapshot` | none, for CI | `0.1.0-snapshot.g<commit>` |

```sh
mtmod bundle ./mod --tag v0.1.0-rc.1 --output dist
```

The number in the tag may differ from the recipe, for example if the mod ships as
part of a bigger product.

To turn a published test release into the final one, with the same files:

```sh
mtmod bundle --from-candidate v0.1.0-rc.1 --tag v0.1.0 --output dist
```

Check out the commit of the test release first. The recipe must be committed.

## Compare with the previous release

Downloads the last release and compares:

```sh
mtmod bundle ./mod --previous-release auto --output dist
```

- Changed files under an existing version are refused. Raise `version`.
- A mod that did not change keeps its version and its exact files, also in a new
  test release.
- The first release has nothing to compare with, and that is fine.

Give a folder instead of `auto` to compare with a local copy from
[`release baseline`](#release-baseline). The previous release must have a
valid [attestation](trust.md). Without access to `tuf-repo-cdn.sigstore.dev`, pass
`--trusted-root` to `publish` and `release baseline`, or to `bundle`
([where to get the file](trust.md#when-githubs-signing-keys-change)).

## Publish

`mtpm` installs only releases that the [release workflow](github-actions.md) attested,
so a bundle that you pack yourself is for trying things out. The workflow runs
`publish` for you. If its last job failed, you can also run it yourself: download
`mtmod-attested-...` from the run and unpack it to `dist`.

```sh
mtmod publish dist --to github --create-release
```

Set `GH_TOKEN` with write access to the repository's contents. The commit must be on
GitHub.

- Before it sends anything, `publish` checks the files and the
  [attestation](trust.md#what-is-checked) as `mtpm` would. If the attestation is
  missing or wrong, it stops.
- `--create-release` makes the tag and the release. Without it the release must
  already exist, with its tag on the same commit.
- `--make-latest=false` stops the release from becoming the repository's latest
  release. The default is `true`.
- If it fails halfway, run `publish` again with the same `dist`.
- `publish` uploads one file, `mtmod-federation.zip`.
- It adds a line to the release notes: the [VirusTotal](#virustotal) result with its
  link, or `Not scanned by VirusTotal`. The rest of the notes stays.

## VirusTotal

If `mtmod` finds a VirusTotal key, in `MOTORTOWN_VT_API_KEY` or the system's
password store, **`bundle` uploads your mod** unless VirusTotal already has it.
Uploads cannot be undone.

```sh
mtmod bundle ./mod --vt off --output dist
```

| Option | Effect |
| --- | --- |
| none | scan if there is a key and wait up to 10 minutes for the result, otherwise skip |
| `--vt lookup-only` | ask by hash, never upload |
| `--vt required` | scan, and fail if there is no key or the scan request fails |
| `--vt off` | do nothing |

The result is stored in the bundle, in `virustotal.attestation.json`, which the attestation
covers: the date, the number of engines and what they found. `mtpm` shows it and stops
if an engine flagged the mod or if there is no result. If the scan did not finish in
time, `vt_status` is `pending_analysis` and the bundle counts as not scanned: delete
the output and run `bundle` again later.

The release workflow [scans when you give it a key](github-actions.md#virustotal).

## Work offline or in a container

`bundle` needs no network without `--previous-release auto` and with `--vt off`.
Outside a Git checkout, add `--commit <full SHA>`.

```sh
docker run --rm --network none --user "$(id -u):$(id -g)" -v "$PWD:/work" \
  ghcr.io/rafal-zelek/motortown-mod-federation/mtmod:v0.0.1-rc.7 \
  bundle ./mod --vt off --output dist
```

For real releases, pin the image by digest. See
[Containers](containers.md#images).

## Older formats

New mods should use a `[mod]` recipe. Two older formats still work.

**`motortown/creator/v1` with `[release]` and `[[packages]]`.** For several
packages in one release, packages that depend on each other, or files installed
elsewhere. `mtmod release init --target DIR --repository OWNER/REPO --package-id ID`
writes one. It also accepts `[bundle] vt`, which a `[mod]`
recipe does not.

**`motortown/release/v1`.** Lists finished packages, each with its own `mod.toml`.
The [test fixture](../tests/e2e/testdata/inert-mod/creator-release.toml) shows its
shape.

`mtmod pack` builds a single package ZIP. Folders and files that start with `#!`
become executable. Mark others with `--executable bin/tool`, or with
`executables = ["bin/tool"]` under `[[artifacts]]`.
