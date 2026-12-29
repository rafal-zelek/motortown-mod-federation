# GitHub Actions

Run the same author commands in any runner that has a compatible `mtmod` binary
or a pinned creator image. The [author guide](getting-started.md#package-author)
covers the checkout, signing, offline and publication commands.

## Optional reusable workflow

The reusable workflow in `.github/workflows/mod-release.yml` accepts a finished
build artifact from the caller run. It runs on GitHub-hosted Ubuntu. Call it at
a pinned Federation revision from a manually dispatched workflow on the mod
repository's default branch. Configure the caller repository variable
`MTMOD_IMAGE` with a compatible image reference ending in `@sha256:<digest>`.
The image must provide `bundle --previous-release auto`, `release verify`, and,
when publication is enabled, `publish --to github`.

The caller checkout must contain `creator-release.toml` and `keyring.json`.
Supply the upload action's `artifact-id` as `artifact_id`, the exact stable
release version as `version`, and map the external key secret
`MTMOD_SIGNING_KEY_PEM`. The bundle job needs `actions: read` and
`contents: read`. It discovers the signed baseline automatically, including
the first release case. Set `vt_lookup: true` to enable advisory hash lookups
and map `VT_API_KEY` for VirusTotal access.

The outputs are `tag`, `artifact_id`, and `artifact_digest` for the verified
bundle artifact. Set `publish: true` and grant `contents: write` if the matching
published GitHub Release already exists. The publish job downloads the exact
verified artifact and attaches one Federation envelope. This lets the caller
keep its regular release assets and notes in its existing workflow.

Callers moving from an older pinned workflow remove the `bootstrap` input and
set `MTMOD_IMAGE`. If publication fails, retry the failed job while the verified
artifact is retained. The publisher checks the release tag's commit and treats
a byte-identical existing envelope as success.
