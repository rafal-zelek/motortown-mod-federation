# GitHub Actions

The release workflow packs, attests, checks and publishes your mod. Your repository
needs only a short file that calls it.

- [A repository with one mod](#a-repository-with-one-mod)
- [Several mods in one repository](#several-mods-in-one-repository)
- [A mod that ships with another product](#a-mod-that-ships-with-another-product)
- [The mod catalog](#the-mod-catalog)
- [Channels](#channels)
- [Inputs, secrets and outputs](#inputs-secrets-and-outputs)
- [Attestation](#attestation)
- [VirusTotal](#virustotal)
- [When a run fails](#when-a-run-fails)
- [Upgrading the workflow](#upgrading-the-workflow)
- [Other CI systems](#other-ci-systems)

## A repository with one mod

Copy [`release.yml`](../examples/hello-mod/.github/workflows/release.yml) from the
example to `.github/workflows/`. It needs:

- a public repository;
- `creator-release.toml` in the root of the repository;
- the mod's files in `mod/`.

[Write a mod](authors.md) sets these up. Then publish a test release and turn it
into the final one:

```sh
gh workflow run release.yml -f tag=v0.1.0-rc.1
gh workflow run release.yml -f tag=v0.1.0 -f promote-from=v0.1.0-rc.1
```

The second run takes the files of the test release and builds nothing. You can
also publish a final release directly: leave out `promote-from`.

If your mod needs a build, add its steps to the `files` job and upload the finished
folder. `actions/upload-artifact` leaves out hidden files and forgets which files
are executable.

## Several mods in one repository

One repository has one release for all its mods: one version, one tag `vX.Y.Z`
and one `mtmod-federation.zip` with a package for each. Write a
[`[[mods]]` recipe](recipe.md#several-mods) and upload, as the input artifact,
a folder with one folder per mod, named by its `id`. The workflow call is the
same. Do not call the workflow once per mod: the runs would fight over the same
release.

## The mod catalog

If the repository has a [`mtmod-catalog.json`](catalog.md) in its root, a run
that publishes checks it first and stops if it is invalid or does not name the
release being made. Run `mtmod catalog` and commit the file in the same change
that raises the version, before the test release: the final release made with
`promote-from` checks the catalog of the test release's commit. With `tag`, the
catalog must name that tag without `-rc.N`. Without a catalog nothing is checked.

## A mod that ships with another product

If your product already creates its own GitHub release, let the workflow attach the
mod to it. Add this job to your release workflow. `release` is your job that creates
the release, `build` the one that uploads the mod's files as `mod-input`.

```yaml
  federation:
    needs: [build, release]
    permissions:
      contents: write
      actions: read
      id-token: write
      attestations: write
    uses: rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml@<tag>
    with:
      channel: rc
      tag: v1.2.3-rc.1
      input-artifact: mod-input
      create-release: false
```

The release must be published, not a draft, and its tag must be on the commit that
the workflow runs on.

## Channels

| Channel | Runs on | Result |
| --- | --- | --- |
| `snapshot` | any event except `pull_request_target` and `workflow_run` | nothing published; files kept with the run |
| `rc` | manual start on the default branch | test release `vX.Y.Z-rc.N` |
| `stable` | manual start on the default branch | final release `vX.Y.Z` |

A snapshot is attested only on the default branch. It is then kept as
`mtmod-federation-<commit>` for 7 days, and `mtpm add ...@<commit>` can install it.
Snapshots of pull requests and other branches are not attested.
They are kept as `mtmod-unattested-<commit>`, and `mtpm` does not install them.

All channels need the permissions `contents: write`, `actions: read`,
`id-token: write` and `attestations: write`, because GitHub checks them before the
run starts.

## Inputs, secrets and outputs

| Input | Default | Meaning |
| --- | --- | --- |
| `channel` | none | `snapshot`, `rc` or `stable` |
| `tag` | none | tag of the release; for `rc` and `stable` |
| `promote-from` | none | the test release to turn into the final one; for `stable` |
| `input-artifact` | none | uploaded artifact with the mod's files; leave out with `promote-from` |
| `recipe` | `creator-release.toml` | path of the recipe |
| `create-release` | `false` | create the GitHub release if there is none |
| `make-latest` | `true` | `false`: this release never becomes the repository's latest release |
| `vt_lookup` | `false` | only look the files up on VirusTotal, never upload them; needs `VT_API_KEY` |

| Secret | Meaning |
| --- | --- |
| `VT_API_KEY` | VirusTotal key, optional; [scans each release](#virustotal) |

| Output | Meaning |
| --- | --- |
| `tag` | tag of the bundle |
| `artifact_id`, `artifact_digest` | the uploaded bundle, with its attestation if it has one |

If the repository also releases an application whose updater reads the latest
release, set `make-latest: false` in the job that calls the workflow:

```yaml
    with:
      make-latest: false
```

`promote-from` must be on the default branch and must be a test release of the same
version: `v1.2.3-rc.1` for `v1.2.3`.

## Attestation

The workflow has GitHub attest each `rc` and `stable` release, and snapshots of the
default branch: a public, signed statement that this workflow made these files for your
repository. It is stored with the files as `release-manifest.sigstore.json`, and `mtpm`
installs nothing without it. [What it proves](trust.md)

- **Call the workflow by a release tag of Federation**, such as `@v0.0.1-rc.7`. `mtpm`
  refuses a mod from a workflow that was called by a commit or a branch, so the run
  stops at once.
- **The repository must be public.** GitHub signs for private repositories in a way
  that others cannot check, so the run fails.

## VirusTotal

Pass the secret `VT_API_KEY`, and the workflow has VirusTotal scan the mod:

```yaml
    secrets:
      VT_API_KEY: ${{ secrets.VT_API_KEY }}
```

- For `rc` and `stable` it **uploads the mod**, unless VirusTotal already has it, and
  waits up to 10 minutes for the result. Uploads cannot be undone.
- With `vt_lookup: true` it uploads nothing. A mod that VirusTotal does not know then
  counts as not scanned.
- A `snapshot` is never uploaded.
- The result becomes part of the release. `mtpm` shows it to server owners.
- A failed or slow scan does not stop the release. It is then published as not
  scanned.

The notes of the GitHub release get one line:

```text
VirusTotal: 0 of 70 engines flag this package (scanned 2026-12-29) https://www.virustotal.com/gui/file/7c88...
```

or, without a result, `Not scanned by VirusTotal`. Your own text in the notes stays.

## When a run fails

If only the publishing job failed, re-run the failed job within 7 days. It uploads
the same files. A finished upload counts as success. Do not re-run all jobs: that makes
a new attestation, and a release that already has the mod does not accept other files.

Publishing jobs of one repository run one at a time. GitHub keeps one waiting and
cancels older waiting ones.

## Upgrading the workflow

The workflow builds `mtmod` from the same version you name after `@`. To upgrade,
change that tag. From a version without [attestation](#attestation), also add the
permissions `id-token: write` and `attestations: write`. It works on github.com, not on GitHub Enterprise Server.

The inputs `artifact_id`, `version` and `publish` are from an earlier version. They
still work when `channel` is empty. The input `keyring`, the secrets `signing-key` and
`MTMOD_SIGNING_KEY_PEM` and the output `signed` are gone. Remove them, or the run does
not start.

## Other CI systems

You can pack and test a mod anywhere with [`mtmod`](mtmod.md). A release that `mtpm`
installs has to come from this workflow on GitHub.
