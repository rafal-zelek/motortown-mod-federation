# mtmod

Pack, check and publish a mod by hand. The [release workflow](github-actions.md) does
this for you, so you need `mtmod` mainly to try things locally and to reload a mod on a
test server.

- [Commands](#commands)
- [bundle](#bundle)
- [Versions and tags](#versions-and-tags)
- [VirusTotal](#virustotal)
- [publish](#publish)
- [catalog](#catalog)
- [reload](#reload)
- [Inspect and compare](#inspect-and-compare)
- [Other recipe formats](#other-recipe-formats)

## Commands

| Command | What it does |
| --- | --- |
| [`bundle`](#bundle) | packs a mod |
| [`publish`](#publish) | uploads an attested bundle to GitHub |
| [`catalog`](#catalog) | writes and checks the mod catalog |
| [`reload`](#reload) | reloads a mod on a test server |
| [`release …`, `compatibility check`](#inspect-and-compare) | checks and compares bundles |
| [`init`, `validate`, `pack`](#other-recipe-formats) | single packages |

## bundle

Run it where `creator-release.toml` is, in a Git repository with a commit.

```sh
mtmod bundle ./mod --output dist
```

```text
vt_status=skipped_no_credentials
/home/you/hello-mod/dist/release-manifest.json
```

(`/home/you/hello-mod` stands for your folder.)

The output folder must be new or empty; the default is `release` inside the packed
folder. It holds:

| File | What it is |
| --- | --- |
| `dedicated.zip` | the mod |
| `release-manifest.json` | the list of release files with their hashes |
| `sbom.spdx.json`, `provenance.json` | contents and source commit |
| `registry-entry.json`, `SHA256SUMS` | index entry and checksums |

It has no `release-manifest.sigstore.json`, the
[attestation](security-model.md#the-attestation), so `mtpm` does not install it. Only
the release workflow adds that file. To try the mod, install the folder itself with
[`mtpm add --dev`](hot-reload.md).

Options:

| Option | Effect |
| --- | --- |
| `--file RECIPE` | another recipe file |
| `--tag v0.1.0-rc.1` | [test or final release](#versions-and-tags) |
| `--snapshot` | a CI build of the commit |
| `--previous-release auto` | compare with the newest final release on GitHub |
| `--previous-release DIR` | compare with a local bundle |
| `--from-candidate v0.1.0-rc.1` | repack a published test release as the final one |
| `--commit SHA` | the source commit, outside a Git checkout |
| `--vt MODE` | see [VirusTotal](#virustotal) |

With a previous release, changed files under an already used version are refused:

```text
package you.hello-mod version 0.1.0 differs from the published package; bump [mod].version
```

`SOURCE_DATE_EPOCH` sets the timestamps in the ZIP.

### In a container

Not run for this page.

```sh
docker run --rm --network none --user "$(id -u):$(id -g)" -v "$PWD:/work" \
  ghcr.io/rafal-zelek/motortown-mod-federation/mtmod:v0.0.1-rc.8 \
  bundle ./mod --vt off --output dist
```

## Versions and tags

`version` in the recipe is `X.Y.Z`. The tag decides the kind of release.

| Option | Release tag | Mod version, for `version = "0.1.0"` |
| --- | --- | --- |
| none | `v0.1.0` | `0.1.0` |
| `--tag v0.1.0-rc.1` | `v0.1.0-rc.1` | `0.1.0-rc.1` |
| `--snapshot` | `ci-<commit>` | `0.1.0-snapshot.g<commit>` |

The number in the tag can differ from the recipe, for a mod that ships with a product.

`--from-candidate` takes the files of a published test release. Check out its commit
first, with the recipe committed, and name the final tag and an output folder:

```sh
mtmod bundle --from-candidate v0.1.0-rc.5 --tag v0.1.0 --output dist
```

## VirusTotal

With a key in `MOTORTOWN_VT_API_KEY` or in the system's password store, **`bundle`
uploads your mod** unless VirusTotal already has it. Uploads are public and cannot be
undone.

| `--vt` | Effect |
| --- | --- |
| not given | scan if there is a key, else skip |
| `lookup-only` | ask by hash, never upload |
| `required` | fail without a key or if the request fails |
| `off` | do nothing |

The result is stored in `virustotal.attestation.json`. If the scan does not finish
within 10 minutes, `vt_status` is `pending_analysis` and the bundle counts as not
scanned.

## publish

The release workflow runs it. Run it yourself only if its last job failed: download the
`mtmod-attested-…` artifact of the run into `dist`, set `GH_TOKEN` with write access to
the contents, and:

```sh
mtmod publish dist --to github --create-release
```

A successful upload was not run for this page. `publish` checks the files and the
attestation before it sends anything. Without an attestation it stops:

```text
verify release before publishing: no GitHub attestation (release-manifest.sigstore.json), so nothing proves who built it. Only releases made by the Federation release workflow in a public repository are accepted
```

| Option | Effect |
| --- | --- |
| `--create-release` | make the tag and release; without it they must exist |
| `--make-latest=false` | do not make it the repository's latest release |

## catalog

Writes the release from your recipe into `mtmod-catalog.json`, the file a player's
launcher shows your client mods from. With `--check` it only verifies the file.
[Mod catalog](catalog.md)

```sh
mtmod catalog
mtmod catalog --check
mtmod catalog --check --online     # also asks github.com if the release files exist
```

## reload

Loads changed Lua files into a running game or server, without a restart. It needs
[`hot_reload = true`](lua-api.md#start-and-reload). Run it in the game or server folder.
[The whole loop](hot-reload.md)

```sh
mtmod reload rafal.production-export
```

```text
rafal.production-export reloaded
```

This was run against the installed host in a test process, not against the game. If the
new code fails, the old code keeps running:

```text
runtime refused reload: …/mtmod/mods/rafal.production-export/Scripts/main.lua:1: boom
```

For a mod that [`mtpm add --dev`](mtpm.md#add---dev) installed, `reload` first brings the
changed files from your working copy:

```text
you.hello-mod DEV (unverified, from /home/you/hello-mod): 2 files updated
you.hello-mod reloaded
```

`--root DIR` names that folder, `--timeout 30s` waits longer than 10 seconds.

## Inspect and compare

```sh
mtmod release verify --directory dist
```

```text
PASS https://github.com/you/hello-mod v0.1.0 (1 packages)
```

`verify` compares the files with `release-manifest.json`. It does not check an
attestation.

| Command | What it does |
| --- | --- |
| `mtmod release inspect --directory dist` | prints the manifest |
| `mtmod release registry-entry --directory dist` | prints the index entry |
| `mtmod release baseline --output previous` | downloads and verifies the newest final release before your recipe's version |
| `mtmod release diff --old A/release-manifest.json --new B/release-manifest.json` | compares two releases |
| `mtmod compatibility check new.toml --previous old.toml` | says which version a `[compatibility]` change needs |

`compatibility check` takes the `mod.toml` files from inside two package ZIPs:

```sh
unzip -p previous/dedicated.zip mod.toml > old.toml
unzip -p dist/dedicated.zip mod.toml > new.toml
mtmod compatibility check new.toml --previous old.toml
```

```text
{
  "PreviousSHA256": "1c3a…",
  "CandidateSHA256": "1c3a…",
  "ChangedFields": null,
  "RequiredVersion": ""
}
```

`bundle` does the work of `release validate --input mod` and
`release build --input mod --output dist`. `release attest --virustotal` adds a report to
a bundle that is not attested yet, and `release ack` adds your comment on a finding.
These two were not run here; they need a VirusTotal key.

## Other recipe formats

Use a [`[mod]` recipe](recipe.md) unless you need several packages, dependencies or
other install paths.

- `motortown/creator/v1` with `[release]` and `[[packages]]`.
  `mtmod release init --target Mods/Hello --package-id you.hello-mod --repository you/hello-mod`
  writes one.
- `motortown/release/v1`, which lists finished packages. See the
  [test fixture](../tests/e2e/testdata/inert-mod/creator-release.toml).

`release init` without a folder as `--target` writes a `[mod]` recipe, with
`[compatibility] mod_loader = "1.x"` already in it:

```sh
mtmod release init --package-id you.hello-mod --repository you/hello-mod --lua Scripts/main.lua
```

```text
Created creator-release.toml. Put finished files in dist/ and run mtmod bundle ./dist.
```

A single package can be made without a recipe:

```sh
mtmod init --package-id you.hello-mod --directory package
mtmod validate package/mod.toml
mtmod pack --manifest package/mod.toml --root package --output hello-mod.zip
```

```text
package/mod.toml
you.hello-mod@0.1.0 valid
8d6a…  hello-mod.zip
```
