# GitHub Actions

A mod repository needs its payload, `creator-release.toml`, a public keyring and
a short workflow that calls Federation. The reusable workflow bundles, signs,
verifies and publishes; the mod repository carries no release scripts.

## Reusable workflow

Add one job after the job that builds the mod. The build job uploads the finished
input directory with `actions/upload-artifact`. Replace `<sha>` with a full
Federation commit SHA.

```yaml
  federation:
    needs: build
    permissions:
      contents: write
      actions: read
    uses: rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml@<sha>
    with:
      channel: rc                  # snapshot, rc or stable
      tag: v1.2.3-rc.1             # rc and stable
      input-artifact: mod-input    # omit when promoting
      recipe: creator-release.toml
      keyring: release/federation/keyring.json
      create-release: false        # attach to the existing product Release
    secrets:
      signing-key: ${{ secrets.MTMOD_SIGNING_KEY_PEM }}
```

To promote a tested candidate, set `channel: stable`, `tag: v1.2.3` and
`promote-from: v1.2.3-rc.1`, and leave `input-artifact` out. The workflow checks
out the commit of the candidate tag, requires it to be on the default branch,
verifies that the signed candidate names the same commit and signs its payload as
the stable release without rebuilding. `channel: stable` with `input-artifact`
and no `promote-from` bundles a fresh build instead.

The calling job grants `contents: write` and `actions: read` for every channel,
because GitHub checks the permissions of all called jobs before the run starts.

### Channels

| Channel | Where it runs | Signing | Result |
| --- | --- | --- | --- |
| `snapshot` | any event except `pull_request_target` and `workflow_run` | on the default branch | artifact `mtmod-federation-<full SHA>`, nothing published |
| `rc` | manual dispatch on the default branch | required | `mtmod-federation.zip` on the Release of `vX.Y.Z-rc.N` |
| `stable` | manual dispatch on the default branch | required | `mtmod-federation.zip` on the Release of `vX.Y.Z` |

`rc` and `stable` fail with a message elsewhere or without a key. A snapshot of
a pull request, of another branch or of a fork without the secret is bundled
unsigned, with a warning in the run, and is kept as `mtmod-unsigned-<full SHA>`;
`mtpm` does not install it. A signed snapshot needs `signing-key`. A recipe with
`bundle.sign = "required"` rejects unsigned bundles.

With `create-release: false` the Release must already be published and its tag
must point to the signed commit, so run the job that creates the product Release
first and list it in `needs`.

### Inputs, secrets and outputs

| Input | Default | Meaning |
| --- | --- | --- |
| `channel` | | `snapshot`, `rc` or `stable` |
| `tag` | | product tag for `rc` and `stable` |
| `promote-from` | | signed RC to promote, `stable` only |
| `input-artifact` | | artifact of this run with the finished input directory |
| `recipe` | `creator-release.toml` | recipe path in the mod repository |
| `keyring` | `keyring.json` | public keyring path, read from the dispatched commit |
| `create-release` | `false` | create the GitHub Release if it is absent |
| `vt_lookup` | `false` | advisory VirusTotal hash lookups, needs `VT_API_KEY` |

The secrets are `signing-key` and the optional `VT_API_KEY`. The outputs are
`tag`, `signed`, `artifact_id` and `artifact_digest` of the bundle artifact.

`actions/upload-artifact` leaves out hidden files and does not keep executable
bits.

### Retries

If publication fails, re-run the failed job while the bundle artifact is retained
(7 days). It publishes the same bytes, and a byte-identical envelope that is
already attached counts as success. Publications of one repository run one at a
time; GitHub keeps only one waiting, and cancels an older waiting one.

### The tool version

The workflow builds `mtmod` from the Federation commit that provides the workflow
itself (`job.workflow_repository` and `job.workflow_sha`), so the `uses:` SHA
pins both and the mod repository configures no image or version. This needs
github.com runners; GitHub Enterprise Server does not provide these values.

### Callers of earlier revisions

`artifact_id`, `version`, `publish` and the `MTMOD_SIGNING_KEY_PEM` secret still
work when `channel` is empty. The `MTMOD_IMAGE` variable is no longer read, and
the workflow now runs `mtmod` from its own revision.

## Other runners

Run the same author commands in any runner that has a compatible `mtmod` binary
or a pinned creator image. The [author guide](getting-started.md#package-author)
covers the checkout, signing, offline and publication commands.
