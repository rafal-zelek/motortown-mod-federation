# Inert author and operator example

From this checkout, run:

```sh
./examples/inert-mod/demo.sh
```

Requires Git and the Go version from `go.mod`. The script builds the current checkout's `mtmod`, copies already-built inert payload files into a temporary directory, derives release commit/source snapshot from the current `HEAD`, creates a one-use Ed25519 seed and repository-scoped trust policy, bundles and verifies the signed release, then removes the directory. VT is explicitly off; no provider credentials, uploads or remote repository operations are used. The ephemeral trust policy demonstrates local verification, not production publisher trust.

`creator-release.toml` is the input template: `prepare.go` supplies the current commit and ephemeral signing identity in its temporary copy. Its package version and asset name match `dist/package/mod.toml`; a real release must update these together. All artifact/config/output/target paths are relative. `dist/package/payload/README.txt` is the finished inert artifact; the bundler does not compile it. No game compatibility testing is claimed.

`mod.toml` declares a directory namespace, a boolean feature, a pinned JSON schema, TOML defaults and JSON config rendering. `motortown.toml` shows the operator's exact package selection, feature override and typed config overrides, targeting a sandbox directory. The feature is validated metadata; this inert payload has no executable behavior.

The local demo ends at verified release assets. The operator profile illustrates a GitHub-hosted release with the same package identity; the example release is not published by this script and cannot be remotely installed until an author publishes those assets and the operator trusts that author's persistent key. Keep real signing keys outside the project. Changing the template's VT policy to `if-available` or `required` authorizes creator uploads when credentials exist.
