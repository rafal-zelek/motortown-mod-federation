# Getting started

## Install the CLIs

From a checkout, run `go install ./cmd/mtpm ./cmd/mtmod`. This puts both
executables in `GOBIN` or, by default, `GOPATH/bin`. Tagged releases package both executables for Linux, macOS and Windows on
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
```

Install the [publisher keyring](trust.md) before contacting the registry.
With the intended target stopped, add and install the package in one command.

```sh
mtpm add https://github.com/owner/repository/package-path@1.2.3 \
  --file server.toml --keyring trusted.json
```

For packages requiring the shared Federation loader, `mtpm` also installs the
hash-pinned official UE4SS 4.0.0 release. Hot reload is off by default: its
triggers and the consoles are disabled by configuration, no reload poller is
installed, and changes take effect on restart. The reload code is still present
in the official DLL, and mods run with the server's full privileges. To allow
`mtmod reload`, set this in the profile:

```toml
[runtime]
hot_reload = true
```

After changing the value, run `mtpm install` without `--locked` and restart the
server. Installation is refused while a UE4SS built-in console, cheat or key
binding mod is enabled; see [the runtime notes](../runtime/README.md). Set
`MTMOD_UE4SS_ARCHIVE` to a local copy of the exact pinned UE4SS ZIP when the
installer must avoid downloading it.

`mtpm` loads UE4SS into the game through the `dwmapi.dll` proxy that it installs
in `MotorTown/Binaries/Win64`. Under Wine or Proton the game process must be
started with a DLL override for it, for example `WINEDLLOVERRIDES="dwmapi=n,b"`
(add it to any overrides you already set). Without the override Wine loads its
own `dwmapi` and no mod starts. An older hand-made UE4SS installation may have
used another proxy name, such as `version.dll` or `xinput1_3.dll`. `mtpm` does
not detect or remove those files, so delete that proxy yourself before the first
start.

A locked plan or reinstall is optional after `add`. Use the package path declared in the signed release. A bare repository URL
works for single-package releases. `@latest` and `@latest-compatible` resolve
to an exact version when adding. `--strict` blocks compatibility warnings.
Use `--feature name=true` or `--config nested.key=value` to pass overrides
validated against the package manifest.

The lock defaults to `server.lock` beside `server.toml`. Preserve the desired
file and lock together for routine deployment. To reinstall a previous
resolution, restore the saved profile and lock together and run
`install --locked`. This requires the historical release and an active trusted
publisher key.

`install --locked` installs exactly what the lock records and writes neither the
profile nor the lock. It fails when they disagree: a direct dependency added or
removed, a different version, source, package path, asset, commit, feature,
config value or `keep_replaced` list, or a different `runtime.hot_reload`. Run
`install` without `--locked` to move the lock to the profile.

When nothing changed since the last successful install, `install --locked`
prints `Installation is already current` and makes no network request. The lock
is what that is checked against: every `add`, `install` and `update` without
`--locked` records in it a digest of the files and settings each package and the
shared runtime own, and the standalone mods they replace. The offline path
requires:

- the same profile and lock bytes, `mtpm` executable, keyring revision and
  `--strict` setting;
- every locked signing key still active and unexpired;
- the owned files and settings in the target matching the lock's digests,
  setting names included letter for letter;
- nothing added inside a directory a package owns.

The legacy and built-in mod checks still run, missing mod data directories are
recreated, and changed secret values or secret file modes are written. An added
file or directory is refused. Anything else takes the normal path, which
contacts GitHub (and VirusTotal when a key is set): it restores a missing owned
file and refuses to overwrite a modified one. An unchanged installation is
therefore not checked against new releases or new VirusTotal findings. The
`.mtpm` directory in the target only speeds this up; rewriting it cannot make
`mtpm` accept files the lock did not record.

A lock written by an earlier `mtpm` has no digests. It still installs, always
over the network, and `install --locked` says so. To enable offline starts, run
`mtpm install` without `--locked` once and keep the new lock. An `mtpm` that
predates these fields (`files_sha256`, `replaces`, `keep_replaced`) rejects a
lock that has them, and a profile with `keep_replaced`: going back to an older
`mtpm` needs the older lock and profile.

`mtpm` also remembers the highest keyring revision used on a target, through
`uninstall` and `prune`, and refuses an older one.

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

### Legacy standalone mods

A package can declare the standalone UE4SS mods it replaces. `plan`, `add`,
`install` and `update` print those names. While UE4SS would load one of them,
the command is refused and `doctor` reports it, because the mod would run twice.
UE4SS loads `ue4ss/Mods/<Name>/` when `mods.txt` has `<Name> : 1` or the
directory contains `enabled.txt`.

1. Stop the server.
2. Remove each listed directory, or set `<Name> : 0` in `mods.txt` and delete
   its `enabled.txt`. Also stop any deployment script from restoring it.
3. Run the command again.

`mtpm` also checks the folders that the `[Overrides]` section of
`UE4SS-settings.ini` adds with `ModsFolderPath` or `+ModsFolderPaths`, and the
list that `ControllingModsTxt` names. Those paths must be relative and stay
inside the target; `mtpm` refuses a setting it cannot check.

To run a standalone mod next to the package that replaces it on purpose, name it
in that package's dependency table and run `install` without `--locked`:

```toml
[dependencies."owner.my-mod"]
version = "1.2.3"
source = "github:owner/repository"
keep_replaced = ["ProductionExport"]
```

`plan` shows the names. Only a direct dependency can carry the list, so add the
table for a package that another one pulls in. When `add` itself is refused,
write the table by hand and run `install`.

`mtpm` never changes these directories or their `mods.txt` lines. A disabled
leftover directory only produces a notice. Run `doctor` after deployments, since
`mtpm` does not watch the target between commands.

### Mod data

Each mod that runs on the shared runtime keeps its persistent files in
`<game-root>/mtmod/data/<mod-id>/`. `mtpm` creates the directory, and every
`mtpm install` recreates it if it is missing. The account running the game
server needs write access to it; adjust ownership if `mtpm` runs as another
user. It must be a real directory, not a symbolic link.

The content belongs to you and the mod. `update`, `remove`, `uninstall` and
`prune` neither change nor delete it, `doctor` does not report it, and a later
install reuses it. To back it up, stop the server and copy `mtmod/data`. To
discard a removed mod's data, delete `mtmod/data/<mod-id>` yourself.

- `verify` checks signatures, archives, configuration and security policy.
- `plan` also previews target ownership changes without applying them.
- `update --check` and `outdated` report available versions.
- `update <id> --to <exact>` installs an explicit version. `remove <id>`
  removes a direct dependency and reconciles the remaining graph.
- `doctor` reports recorded target and metadata drift, files and directories
  added inside a directory a package owns, and enabled legacy standalone mods.
- `uninstall` removes eligible package-owned paths and preserves modified
  files and the profile. After uninstall, `prune` clears the generated
  lock and ownership index. Add `--profile` to remove the desired file too.

## Running in a container or Kubernetes

Each tagged release publishes two multi-arch (`linux/amd64`, `linux/arm64`)
images that contain the same binaries as its Linux archives:

- `ghcr.io/rafal-zelek/motortown-mod-federation/mtpm`, for server operators;
- `ghcr.io/rafal-zelek/motortown-mod-federation/mtmod`, for mod authors' CI.

The image tag is the release tag, such as `v0.0.1-rc.3`. `latest` exists only
once there has been a release without a prerelease suffix. Pin by digest: the
release's `IMAGES` file, also covered by `SHA256SUMS`, has one
`name:tag@sha256:digest` line per image. Both images and the release archives
carry build provenance, which the GitHub CLI checks:

```sh
gh attestation verify "oci://ghcr.io/rafal-zelek/motortown-mod-federation/mtpm@sha256:<digest>" \
  --repo rafal-zelek/motortown-mod-federation
gh attestation verify motortown-federation-linux-amd64.tar.gz \
  --repo rafal-zelek/motortown-mod-federation
```

Maintainer note: GHCR can create a new package as private. After the first
publication, check each package's settings and set its visibility to public once,
or anonymous pulls fail.

To build an image yourself, use the release archives, whose checksums you have
verified, and the release's source checkout:

```sh
mkdir -p image
for arch in amd64 arm64; do
  tar -xzf "motortown-federation-linux-$arch.tar.gz" -O \
    "motortown-federation-linux-$arch/mtpm" > "image/mtpm-$arch"
done
cp LICENSE image/
docker buildx build --platform linux/amd64,linux/arm64 -f docker/mtpm/Dockerfile \
  --build-arg VERSION="$VERSION" --build-arg REVISION="$(git rev-parse HEAD)" \
  --tag "$MTPM_IMAGE" --push image
```

Run `mtpm` as an init container before the game container:

```yaml
initContainers:
  - name: mtpm
    image: ghcr.io/rafal-zelek/motortown-mod-federation/mtpm@sha256:<digest>
    args: [install, --locked, --non-interactive, --file, /profile/server.toml,
           --lockfile, /profile/server.lock, --keyring, /profile/keyring.json]
    securityContext:
      runAsUser: 1000 # the UID the game server runs as
      runAsNonRoot: true
      readOnlyRootFilesystem: true
    volumeMounts:
      - { name: profile, mountPath: /profile, readOnly: true }
      - { name: game, mountPath: /game }
      - { name: tmp, mountPath: /tmp }
volumes:
  - { name: tmp, emptyDir: {} }
```

- **Profile.** `target.root` must be the absolute path of the game volume
  (`/game` above): a relative root resolves beside the profile. Keep the profile
  path stable, because the installation records it. Create the lock beforehand
  with `add` or `install` against a copy of the server; the lock does not contain
  the root.
- **User.** Use the game's UID. `<game-root>/.mtpm` must be owned by that UID with
  no group or other permissions, and secret files are written with mode `0600`.
  If Kubernetes applies `fsGroup` to the game volume, it adds group permissions
  and `mtpm` then refuses `.mtpm`.
- **Writable paths.** `<game-root>/.mtpm` (state and journal), `<game-root>/mtmod`,
  `<game-root>/MotorTown/Binaries/Win64` (`dwmapi.dll` and `ue4ss/`), any other
  path a package installs into, and the parents of those paths, where `mtpm`
  stages replacements. The simplest setup is a game volume writable by that UID.
  `/tmp` (or `TMPDIR`) holds downloaded packages and the runtime archive of about
  21 MB. The profile mount can stay read-only with `--locked`.
- **What is read from where.** `--locked` takes packages, versions, releases,
  features and config from the lock and fails if the profile disagrees, also
  about `keep_replaced` and `runtime.hot_reload`. The target, secrets, security
  policy and `install` settings come from the profile. Non-interactive runs need the
  `security.acknowledge_findings` entries for any finding.
- **Network.** None while the installation is current. Otherwise HTTPS to
  `api.github.com` and GitHub's asset hosts (`*.githubusercontent.com`, and
  `*.blob.core.windows.net` for CI artifacts), `github.com` for the first UE4SS
  download unless `MTMOD_UE4SS_ARCHIVE` names a local copy, and
  `www.virustotal.com` when a key is set.
- **Credentials.** A public repository needs none. There is no credential store
  in the image; pass `MOTORTOWN_GITHUB_TOKEN` or `MOTORTOWN_VT_API_KEY` in the
  environment when needed.
- **Stopped server.** The game must not be running while `mtpm` changes files;
  `mtpm` does not check this. An init container ordering covers one pod only, so
  make sure no other pod uses the volume (for a Deployment, use the `Recreate`
  strategy).
- **Upgrading and rolling back the image.** Use a lock refreshed by the new
  version to get offline starts. An older image rejects such a lock and a profile
  with `keep_replaced`, so roll back the image together with both files.
- **Interruption.** `SIGTERM` cancels the install like Ctrl-C. An interrupted
  commit, including one killed outright, is rolled back by the next run.
- **Wine.** Set the `dwmapi` DLL override described above on the game container.

## Package author

Initialize once from the mod checkout and commit `creator-release.toml` alongside the source.

```sh
mtmod release init --repository owner/my-mod --package-id owner.my-mod --lua Scripts/main.lua
mtmod bundle ./dist --unsigned
```

A dedicated mod requires a Lua entrypoint, given with `--lua`. Add
`--native native/mod.dll` to also declare a native library, which the Lua
entrypoint loads. Both paths are relative to the finished build. `bundle`
requires a signing key (`MTMOD_SIGNING_KEY_FILE`, `--key-file` or
`MTMOD_SIGNING_KEY_PEM`) unless you pass `--unsigned` or the recipe sets
`bundle.sign = "off"`. The repository option can be omitted for a
GitHub `origin` in the checkout.

If the mod was earlier distributed as a standalone UE4SS mod, list its old
directory names under `ue4ss/Mods`, so that operators cannot run both copies.

```toml
[mod]
replaces = ["ProductionExport", "ProductionExportReload"]
```

The list is part of the signed package manifest. It takes at most 16 names of
letters, digits, `_`, `-` and inner `.`, and none of the UE4SS built-in mods or
`MTModHost`. Changing it needs a new `[mod]` version but is not a compatibility
contract change. An `mtpm` without support for `replaces` rejects the package,
including when `latest` selects it, so ask operators to upgrade `mtpm` first.

Your existing build produces `dist/`. The recipe declares the package identity,
base version, installation target and any variant inputs. Bundling writes the
package ZIPs, SPDX inventory, in-toto packaging provenance, release manifest,
registry entry and checksums to `dist/release/`. Use `--output` to choose another
new or empty directory. Keep previous bundles outside the build inputs when
using a separate output directory. Set `SOURCE_DATE_EPOCH` to control ZIP
timestamps.

### CI and production

Use a released `mtmod` binary, or the
`ghcr.io/rafal-zelek/motortown-mod-federation/mtmod` image pinned by digest (from
the release's `IMAGES` file).
A build or pull request can bundle the checkout with `mtmod bundle ./dist --snapshot`.
Add `--unsigned` where no signing key is available, such as a fork pull request.
The snapshot uses `ci-<commit>` as its tag and incorporates the commit into the
package version. Set `--tag v1.4.0-rc.2` for a release candidate. This uses
`1.4.0-rc.2` as the product release version and applies `-rc.2` to the package
base version in `[mod]`. With `--previous-release auto`, a mod that has not
changed since its published stable version keeps that version and its exact
bytes in the candidate; a changed mod needs a new `[mod]` version. A bundle without a channel flag uses that base version
for both the package and release.

Configure `MTMOD_SIGNING_KEY_FILE` with the path to an external private key and
`MTMOD_TRUSTED_KEYRING` with the path to the [public keyring](trust.md). In CI these
can point to mounted files. For an explicit key path, pass `--key-file` or
`--keyring`. Run the following from the mod checkout to build a signed release
and enforce version changes against the latest applicable signed baseline.

```sh
mtmod bundle ./dist --previous-release auto
```

The first release is detected automatically. Discovery or verification errors
stop the build. Private repositories need a read-only `MOTORTOWN_GITHUB_TOKEN`
for discovery. A `[mod]` recipe uses the VirusTotal policy `if-available`: without a key the
lookup is skipped, with one the ZIP can be uploaded. Set `off` to keep it local.
`--vt lookup-only` allows hash lookups for the finished package ZIPs.

For an offline signing job, use `--previous-release /path/to/verified/release`
with a local copy of the previous release, or omit `--previous-release` for a
local smoke test without the historical version comparison. To cache the baseline
in a separate networked job, use `mtmod release baseline --keyring keyring.json
--output previous` with the same recipe and candidate version. The first release
leaves the destination uncreated. On a source export, pass the immutable
checkout SHA with `--commit`.

The same bundle command works in the creator image (set `MTMOD_IMAGE` to the
pinned reference above) with the checkout
mounted at `/work`. For example, an offline smoke test can run with networking
disabled. Run with the local UID and GID so the output belongs to the caller.

```sh
docker run --rm --network none --user "$(id -u):$(id -g)" \
  -v "$PWD:/work" "$MTMOD_IMAGE" bundle ./dist --unsigned
```

### Optional publication

Configure `GH_TOKEN` with contents write permission for the destination
repository. A standalone mod author can then publish a signed bundle in one
command after bundling.

```sh
mtmod publish dist/release --to github --create-release
```

For a shared product release such as Companion, leave off `--create-release`
and publish the product release through its own workflow before attaching
`mtmod-federation.zip`. In either mode the tag must point to the signed
commit. The standalone mode publishes only after the verified package reaches
its draft, keeps RCs as prereleases, and resumes a matching draft from the
same signed output. CI snapshots use CI artifact storage.

Set `MTMOD_TRUSTED_KEYRING` once for both bundling and publication, or pass
`--keyring`. Preserve the exact signed output for publication and retry. The
[GitHub Actions adapter](github-actions.md) is optional.

### Existing low-level manifests

Existing `motortown/release/v1` specs remain supported, including externally supplied attestations. See the [low-level inert package example](../examples/inert-mod/README.md).

For the low-level `mtmod pack` and `source_root` interface, ZIPs use
portable permissions. Directories, payloads beginning with a `#!` shebang,
and explicitly declared executable payloads use mode `0755`. Other files,
including the embedded package manifest, use `0644`. The builder ignores
host filesystem mode bits. For a native binary or another executable
without a shebang, pass `mtmod pack --executable bin/tool` or add
`executables = ["bin/tool"]` to the corresponding `[[artifacts]]` table.
The paths are relative to the package root. Bundling a prebuilt ZIP
preserves the original ZIP bytes and modes.

Set the creator's VirusTotal policy to `off` to keep artifacts local.
Creator policies `if-available` and `required` can upload ZIPs to VirusTotal.
