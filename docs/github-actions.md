# GitHub Actions release adapter

Call `.github/workflows/mod-release.yml` at a pinned Federation revision from
a manually dispatched workflow on the caller repository's default branch.
Give the calling job `actions: read` and `contents: write`. The adapter uses
a read-only token for verification, and its publication job uses write
permissions only when `publish` is enabled. The caller decides which operators can dispatch or retry its
release workflow.

The build job uploads the final artifacts with `actions/upload-artifact`
and passes the upload's `artifact-id` to the adapter as `artifact_id`. Pass
an exact stable `version` and explicitly map the repository secret
`MTMOD_SIGNING_KEY_PEM` containing the PKCS#8 private key. The caller root
contains `creator-release.toml` from `mtmod release init`. The repository
in its release section must identify the caller. The tag is the configured
`tag_prefix` plus the input version, with `v` as the default. Commit the public
keyring at `keyring.json` or set `signing.keyring` to its repository-relative
path. Enable signing in the recipe.

- `bootstrap` allows bundling when there is no earlier published stable release
  under the prefix. Set it on the first release. Later runs require a verified
  baseline and enforce the package compatibility version rules.
- `vt_lookup` enables advisory hash lookup. Optionally map `VT_API_KEY`; the
  adapter never uploads files to VirusTotal.
- `publish` defaults to false. With it enabled, the adapter publishes the exact
  signed artifact from verification in the caller's repository. Outputs are
  `tag`, `artifact_id`, and `artifact_digest` for downstream jobs.

If upload or publication fails, rerun **failed jobs** while the verified
artifact is retained and the commit is still at the default branch tip.
The publisher resumes its matching draft and reuses assets that match by
SHA-256. It can recover an empty failed upload placeholder. It refuses to
replace existing release assets or move tags. A rerun that reaches an already
published release succeeds only when the tag and all asset digests match.
Regenerating the bundle may produce a different advisory snapshot, so a full
rerun is not a substitute for reusing the verified artifact.
