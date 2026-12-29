# Containers and Kubernetes

Run `mtpm` before the game starts, so the server always has the mods in your lock
file.

- [Images](#images)
- [Kubernetes](#kubernetes)
- [Things to get right](#things-to-get-right)
- [Mods that are flagged or not scanned](#mods-that-are-flagged-or-not-scanned)
- [Network and keys](#network-and-keys)
- [Upgrading](#upgrading)
- [Build the image yourself](#build-the-image-yourself)

## Images

| Image | For |
| --- | --- |
| `ghcr.io/rafal-zelek/motortown-mod-federation/mtpm` | servers |
| `ghcr.io/rafal-zelek/motortown-mod-federation/mtmod` | mod authors' CI |

Both are for `linux/amd64` and `linux/arm64`. The tag is the release, such as
`v0.0.1-rc.7`. `latest` appears with the first release that is not a test release.

Pin by digest. The `IMAGES` file of each
[release](https://github.com/rafal-zelek/motortown-mod-federation/releases) lists
them. To check where an image came from:

```sh
gh attestation verify "oci://ghcr.io/rafal-zelek/motortown-mod-federation/mtpm@sha256:<digest>" \
  --repo rafal-zelek/motortown-mod-federation
```

The same command works for a downloaded archive: give the file name instead of
`oci://...`.

## Kubernetes

1. Create `server.toml` and its lock file on a copy of the server,
   as in [Install a mod](operators.md). Use `--file server.toml`. The copy should
   contain `MotorTownServer-Win64-Shipping.exe`, so that `mtpm` can check it.
2. Set `target.root` in `server.toml` to where the game volume is mounted, here
   `/game`. The lock file does not contain the path, so it stays valid.
3. Put the two files in a ConfigMap or volume and add this init container:

```yaml
initContainers:
  - name: mtpm
    image: ghcr.io/rafal-zelek/motortown-mod-federation/mtpm@sha256:<digest>
    args: [install, --locked, --non-interactive, --file, /profile/server.toml,
           --lockfile, /profile/server.lock]
    securityContext:
      runAsUser: 1000 # the user the game server runs as
      runAsNonRoot: true
      readOnlyRootFilesystem: true
    volumeMounts:
      - { name: profile, mountPath: /profile, readOnly: true }
      - { name: game, mountPath: /game }
      - { name: tmp, mountPath: /tmp }
volumes:
  - { name: tmp, emptyDir: {} }
```

4. Set `WINEDLLOVERRIDES="version=n,b"` on the game container. If it already has a
   value, add `;version=n,b` to the end, for example
   `WINEDLLOVERRIDES="mscoree,mshtml=;version=n,b"`.

If nothing changed, the init container prints `Installation is already current`
and uses no network.

## Things to get right

- **Game first.** If another init container downloads the game, it must run before
  `mtpm`.
- **Same user.** Run `mtpm` as the user the game runs as. That user must own
  `/game/.mtpm`, and nobody else may have access to it.
- **No `fsGroup` on the game volume.** It opens `.mtpm` to a group, and `mtpm`
  then stops with `must be private and owned by the current user`.
- **Writable volume.** `mtpm` writes in `.mtpm`, `mtmod` and
  `MotorTown/Binaries/Win64`. `/tmp` needs about 21 MB plus the size of
  the mods.
- **One pod at a time.** The game must not run while `mtpm` works. For a
  Deployment, use the `Recreate` strategy.
- **Fixed paths.** `mtpm` remembers the path of the settings file. A different
  path later gives `target ownership belongs to profile`.
- **Scan results.** See [below](#mods-that-are-flagged-or-not-scanned).

Stopping the container cancels the install. If it was killed halfway, the next run
restores the previous state first.

## Mods that are flagged or not scanned

CI jobs and init containers need no flag for this and never wait for an answer.
You decide once, on the copy of the server:

```sh
mtpm add https://github.com/you/hello-mod@0.1.0 --allow no-scan
```

`mtpm` writes the decision to the settings file, with the SHA-256 of the package.
Deploy that file and its lock file together. `install --locked` then accepts exactly
this package.

A new version is a new package. Until someone runs `mtpm update ... --allow ...` for
it and deploys both files, the container stops with an error.
[How to accept a result](mtpm.md#virus-scan-results)

## Network and keys

| Host | When |
| --- | --- |
| `github.com`, `*.githubusercontent.com` | downloading mods and, unless `MTMOD_UE4SS_ARCHIVE` names a local copy, UE4SS |
| `tuf-repo-cdn.sigstore.dev` | commands without `--locked`; they go on without it as long as they [know the keys](trust.md#when-githubs-signing-keys-change) |
| `api.github.com` | commands without `--locked`, mods pinned to a commit |
| `*.blob.core.windows.net` | mods pinned to a commit |
| `www.virustotal.com` | only with a VirusTotal key |

All over HTTPS. The image has no password store, so pass `MOTORTOWN_GITHUB_TOKEN`
and `MOTORTOWN_VT_API_KEY` as environment variables if you need them.

`install --locked` needs no GitHub token, except for mods pinned to a commit. For `add`,
`update` and `outdated`, set one if other programs share your network address:
without a token, GitHub allows 60 API requests per hour for the whole address.

## Upgrading

A container that only runs `--locked` never learns new Sigstore keys. If it stops with
`is unknown to`, use a newer `mtpm` image. Or put
`.mtpm/sigstore/trusted_root.json` from the copy of the server next to the other two
files and add `--trusted-root, /profile/trusted_root.json` to `args`.
[Why](trust.md#when-githubs-signing-keys-change)

After changing the `mtpm` version, run `mtpm install` once with the new version and
save the new lock file. Until then every start needs the network.

An older `mtpm` may not read a newer lock file. To go back, restore the image and
both files together.

## Build the image yourself

Use the release archives, after checking them against `SHA256SUMS`, and a checkout
of the same release.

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

For maintainers: GitHub may create a new image as private. After the first
release, set each image to public once, or nobody can download it.
