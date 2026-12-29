# GitHub Actions

The release workflow packs, signs, checks and publishes your mod. Your repository
needs only a short file that calls it.

- [A repository with one mod](#a-repository-with-one-mod)
- [A mod that ships with another product](#a-mod-that-ships-with-another-product)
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

- `creator-release.toml` and `keyring.json` in the root of the repository;
- the mod's files in `mod/`;
- the private key in the secret `MTMOD_SIGNING_KEY_PEM`.

[Write a mod](authors.md) sets these up. Then publish a test release and turn it
into the final one:

```sh
gh workflow run release.yml -f tag=v0.1.0-rc.1
gh workflow run release.yml -f tag=v0.1.0 -f promote-from=v0.1.0-rc.1
```

The second run signs the files of the test release again and builds nothing. You can
also publish a final release directly: leave out `promote-from`.

If your mod needs a build, add its steps to the `files` job and upload the finished
folder. `actions/upload-artifact` leaves out hidden files and forgets which files
are executable.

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
    secrets:
      signing-key: ${{ secrets.MTMOD_SIGNING_KEY_PEM }}
```

The release must be published, not a draft, and its tag must be on the commit that
the workflow runs on.

## Channels

| Channel | Runs on | Result |
| --- | --- | --- |
| `snapshot` | any event except `pull_request_target` and `workflow_run` | nothing published; files kept with the run |
| `rc` | manual start on the default branch | test release `vX.Y.Z-rc.N` |
| `stable` | manual start on the default branch | final release `vX.Y.Z` |

A snapshot is signed only on the default branch. It is then kept as
`mtmod-federation-<commit>` for 7 days, and `mtpm add ...@<commit>` can install it.
Snapshots of pull requests, other branches and forks without the key are unsigned.
They are kept as `mtmod-unsigned-<commit>`, and `mtpm` does not install them.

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
| `keyring` | `keyring.json` | path of the keyring |
| `create-release` | `false` | create the GitHub release if there is none |
| `vt_lookup` | `false` | only look the files up on VirusTotal, never upload them; needs `VT_API_KEY` |

| Secret | Meaning |
| --- | --- |
| `signing-key` | the private key; required for `rc` and `stable` |
| `VT_API_KEY` | VirusTotal key, optional; [scans each release](#virustotal) |

| Output | Meaning |
| --- | --- |
| `tag` | tag of the bundle |
| `signed` | `true` or `false` |
| `artifact_id`, `artifact_digest` | the uploaded bundle |

`promote-from` must be on the default branch and must be a test release of the same
version: `v1.2.3-rc.1` for `v1.2.3`.

## Attestation

For a public repository, the workflow also has GitHub attest each `rc` and `stable`
release: a public, signed statement that this workflow made these files for your
repository. It is stored in the published ZIP as `release-manifest.sigstore.json`.
`mtpm` does not check it yet; your key still decides.

Call the workflow by a release tag of Federation, such as `@v1.2.3`. A later `mtpm`
will not accept an attestation from a workflow that was called by a commit or a
branch. A private repository gets no attestation.

## VirusTotal

Pass the secret `VT_API_KEY`, and the workflow has VirusTotal scan the mod:

```yaml
    secrets:
      signing-key: ${{ secrets.MTMOD_SIGNING_KEY_PEM }}
      VT_API_KEY: ${{ secrets.VT_API_KEY }}
```

- For `rc` and `stable` it **uploads the mod**, unless VirusTotal already has it, and
  waits up to 10 minutes for the result. Uploads cannot be undone.
- With `vt_lookup: true` it uploads nothing. A mod that VirusTotal does not know then
  counts as not scanned.
- A `snapshot` is never uploaded.
- The result is signed with the release. `mtpm` shows it to server owners.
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
change that tag. From a version without [attestation](#attestation), also add the two
new permissions. It works on github.com, not on GitHub Enterprise Server.

The inputs `artifact_id`, `version` and `publish` and the secret
`MTMOD_SIGNING_KEY_PEM` are from an earlier version. They still work when `channel`
is empty.

## Other CI systems

Run `mtmod` yourself, from a release or the container image.
[mtmod](mtmod.md#publish-without-the-workflow) has the commands.
