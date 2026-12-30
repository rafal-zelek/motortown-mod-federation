# Release workflow

The reusable workflow `mod-release.yml` packs, attests and publishes your mod. It is the
only way to make a release that `mtpm` installs.

The `gh` commands and runs on this page were not executed for it.

- [One mod per repository](#one-mod-per-repository)
- [Several mods in one repository](#several-mods-in-one-repository)
- [Add the mod to your product's release](#add-the-mod-to-your-products-release)
- [The mod catalog](#the-mod-catalog)
- [Channels](#channels)
- [Inputs, secrets and outputs](#inputs-secrets-and-outputs)
- [Rules](#rules)
- [VirusTotal](#virustotal)
- [When a run fails](#when-a-run-fails)

## One mod per repository

Copy [`release.yml`](../examples/hello-mod/.github/workflows/release.yml) to
`.github/workflows/`. It expects `creator-release.toml` in the root and the mod in
`mod/`. Run it by hand:

```sh
gh workflow run release.yml -f tag=v0.1.0-rc.1
gh workflow run release.yml -f tag=v0.1.0 -f promote-from=v0.1.0-rc.1
```

The second run takes the files of the test release and builds nothing. Without
`promote-from` it builds a final release directly.

If your mod needs a build, add the steps to the `files` job and upload the finished
folder. `actions/upload-artifact` drops hidden files and executable bits.

## Several mods in one repository

One repository has one release for all its mods: one version, one tag `vX.Y.Z` and one
`mtmod-federation.zip` with a package for each. Write a
[`[[mods]]` recipe](recipe.md#several-mods) and upload, as the input artifact, a folder
with one folder per mod, named by its `id`. The workflow call is the same. Do not call
the workflow once per mod: the runs would fight over the same release.

## Add the mod to your product's release

If your repository already creates a release, let the workflow attach the mod to it.
`build` uploads the mod's files as the artifact `mod-input`, `release` creates the
release.

```yaml
  federation:
    needs: [build, release]
    permissions:
      contents: write
      actions: read
      id-token: write
      attestations: write
    uses: rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml@v0.0.1-rc.8
    with:
      channel: rc
      tag: v1.2.3-rc.1
      input-artifact: mod-input
```

The release must be published, not a draft, with its tag on the commit of the run. If
the repository's app updater reads the latest release, add `make-latest: false`.

## The mod catalog

If the root of the repository has a [`mtmod-catalog.json`](catalog.md), a run that
publishes checks it first and stops if it is invalid or does not name the release being
made. Run `mtmod catalog` and commit the file in the same change that raises the version,
before the test release: the final release made with `promote-from` checks the catalog of
the test release's commit. With `tag`, the catalog must name that tag without `-rc.N`.
A test release adds a notice to the run: the final release that the catalog names must be
published before players can install.
Without a catalog nothing is checked.

## Channels

| Channel | Runs on | Result |
| --- | --- | --- |
| `rc` | manual start on the default branch | test release `vX.Y.Z-rc.N` |
| `stable` | manual start on the default branch | final release `vX.Y.Z` |
| `snapshot` | any event but `pull_request_target` and `workflow_run` | nothing published; files kept with the run for 7 days |

A snapshot of the default branch is attested, and `mtpm add ...@<commit>` installs it.
Snapshots of pull requests and other branches are not.

## Inputs, secrets and outputs

| Input | Default | Meaning |
| --- | --- | --- |
| `channel` | | `rc`, `stable` or `snapshot` |
| `tag` | | release tag, for `rc` and `stable` |
| `promote-from` | | test release to turn into the final one, for `stable` |
| `input-artifact` | | artifact of this run with the mod's files; not with `promote-from` |
| `recipe` | `creator-release.toml` | path of the recipe |
| `create-release` | `false` | create the GitHub release if there is none |
| `make-latest` | `true` | `false`: never the repository's latest release |
| `vt_lookup` | `false` | only look files up on VirusTotal, never upload |

| Secret | Meaning |
| --- | --- |
| `VT_API_KEY` | optional VirusTotal key |

| Output | Meaning |
| --- | --- |
| `tag` | tag of the bundle |
| `artifact_id`, `artifact_digest` | the uploaded bundle |

## Rules

- The repository must be public. Otherwise the run fails.
- Call the workflow by a release tag of this repository, such as `@v0.0.1-rc.8`, not by
  a branch or commit. `mtpm` refuses anything else.
- The job needs `contents: write`, `actions: read`, `id-token: write` and
  `attestations: write` on every channel.
- `promote-from` must be on the default branch and have the same version: `v1.2.3-rc.1`
  for `v1.2.3`.
- github.com only, not GitHub Enterprise Server.
- Only GitHub-hosted runners. The job that signs checks the files again, and asks GitHub
  where the job before it ran. It refuses a self-hosted runner that has the label
  `ubuntu-24.04`. Your own `build` job can run anywhere.

The workflow builds `mtmod` from the tag you name, so changing the tag upgrades both.

## VirusTotal

```yaml
    secrets:
      VT_API_KEY: ${{ secrets.VT_API_KEY }}
```

- `rc` and `stable` then **upload the mod**, unless VirusTotal already has it, and wait
  up to 10 minutes for the result. Uploads cannot be undone.
- With `vt_lookup: true` nothing is uploaded.
- A `snapshot` is never uploaded.
- A failed or slow scan does not stop the release. It is published as not scanned.

The notes of the GitHub release get the result, such as:

```text
VirusTotal: 0 of 65 engines flag this package (scanned 2026-12-29) https://www.virustotal.com/gui/file/c18c…
```

or `Not scanned by VirusTotal`.

## When a run fails

If only the publishing job failed, re-run that job within 7 days. It uploads the same
files. Do not re-run all jobs: that makes a new attestation, and a release that already
has the mod does not take other files.

Publishing jobs of one repository run one at a time. GitHub keeps one waiting and
cancels older waiting ones.
