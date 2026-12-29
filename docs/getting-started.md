# Getting started

## Install the CLIs

From a checkout, run `go install ./cmd/mtpm ./cmd/mtmod`. This puts both
executables in `GOBIN` or, by default, `GOPATH/bin`. Tagged releases of the
private project package both executables for Linux, macOS and Windows on
amd64 and arm64. Verify the archive against the tagged release's
`SHA256SUMS` before extracting it.

## Server operator

Create a profile and edit `target.root` to point to a dedicated server
directory or a test copy. Relative paths resolve beside the desired file.
Set `target.game_build` to the exact Motor Town build, such as
`0.7.21-B1194`, and declare the loader and platform when the mods depend
on them.

```sh
mtpm init --file server.toml
mtpm add https://github.com/owner/repository/package-path@1.2.3 \
  --file server.toml --keyring trusted.json
mtpm plan --locked --file server.toml --keyring trusted.json
mtpm install --locked --file server.toml --keyring trusted.json
```

Use the package path declared in the signed release. A bare repository URL
works for single-package releases. `@latest` and `@latest-compatible` resolve
to an exact version when adding. `--strict` blocks compatibility warnings.
Use `--feature name=true` or `--config nested.key=value` to pass overrides
validated against the package manifest.

The lock defaults to `server.lock` beside `server.toml`. Preserve the desired
file and lock together for routine deployment. To reinstall a previous
resolution, pass the saved lock with `--lockfile` and run `install --locked`.
This requires the historical release and an active trusted publisher key.
The locked installation uses the lock's versions and configuration and
preserves the desired file.

Install the [publisher keyring](trust.md) before contacting the registry.
Set `MOTORTOWN_TRUST_KEYRING` to avoid repeating the keyring option. For a
private GitHub repository, use `mtpm auth github` or
`MOTORTOWN_GITHUB_TOKEN`.

### Security findings

`mtpm security findings` displays the signed publisher snapshot and the
independent VirusTotal result when available. `mtpm auth vt` stores a key
in the platform credential store. For ephemeral automation use
`MOTORTOWN_VT_API_KEY` or pipe a key to a command with `--vt-key-stdin`.
The environment key takes precedence. Without direct results mtpm
displays the publisher snapshot and reports the missing independent evidence.
Set `[security].require_independent = true` in the desired profile to
require a direct report.

Interactive installs prompt for unresolved fingerprints. Headless installs
require the matching `security.acknowledge_findings` declaration. For
`add`, `--accept-finding <fingerprint>` records consent explicitly.

### Local secrets and cleanup

Bind server settings to external credentials in the desired file.

```toml
[secrets]
"DedicatedServerConfig.json#/HostWebAPIServerApiKey" = "env:MOTOR_TOWN_SERVER_TOKEN"
```

Use an environment reference or an absolute file reference, such as
`file:/run/secrets/motortown-api-key` or `file:/C:/secrets/motortown-api-key`
on Windows. Each destination identifies a JSON object key within the target.
The installer rejects overlaps with package-owned paths and keeps the
credential values out of the lock and ownership metadata. Secret
destinations use mode `0600` on POSIX. Protect these paths with the target
directory's ACL on Windows. The settings remain after uninstall.

- `verify` checks signatures, archives, configuration and security policy.
- `plan` also previews target ownership changes without applying them.
- `update --check` and `outdated` report available versions.
- `update <id> --to <exact>` installs an explicit version. `remove <id>`
  removes a direct dependency and reconciles the remaining graph.
- `doctor` reports recorded target and metadata drift.
- `uninstall` removes eligible package-owned paths and preserves modified
  files and the profile. After uninstall, `prune` clears the generated
  lock and ownership index. Add `--profile` to remove the desired file too.

## Package author

Start with the [inert example](../examples/inert-mod/README.md). Put
finished artifacts and a canonicalizable `mod.toml` in the package
directory. Declare each binary install namespace and any explicit shared-file
ownership. Map the package paths and versions in `creator-release.toml`.

```sh
mtmod bundle ./dist --key-file /path/to/ed25519.seed
mtmod release verify --directory dist/release --keyring trusted.json
```

ZIPs produced by `mtmod pack` and `bundle` from a `source_root` use
portable permissions. Directories, payloads beginning with a `#!` shebang,
and explicitly declared executable payloads use mode `0755`. Other files,
including the embedded package manifest, use `0644`. The builder ignores
host filesystem mode bits. For a native binary or another executable
without a shebang, pass `mtmod pack --executable bin/tool` or add
`executables = ["bin/tool"]` to the corresponding `[[artifacts]]` table.
The paths are relative to the package root. Bundling a prebuilt ZIP
preserves the original ZIP bytes and modes.

Publish the resulting ZIPs, signed release manifest, detached signature
and associated files under the matching GitHub Release tag. The bundler
uses the finished artifacts already present in `./dist`. Set the creator's
VT policy to `off` when artifacts must stay local. Creator policies
`if-available` and `required` can upload ZIPs to VirusTotal.
