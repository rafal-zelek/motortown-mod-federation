# Containers and Kubernetes

Run `mtpm install --locked` before the game starts, so the server has exactly the mods
in your lock file.

No container or cluster was run for this page. `install --locked` was run on macOS with
the two files linked into a separate folder, as a ConfigMap mounts them.

## Images

| Image | For |
| --- | --- |
| `ghcr.io/rafal-zelek/motortown-mod-federation/mtpm` | servers |
| `ghcr.io/rafal-zelek/motortown-mod-federation/mtmod` | mod authors' CI |

`linux/amd64` and `linux/arm64`. The tag is the release, such as `v0.0.1-rc.8`. There is
no `latest` tag until there is a final release. Pin by digest: the `IMAGES` file of each
[release](https://github.com/rafal-zelek/motortown-mod-federation/releases) lists them.

To check where an image or a downloaded archive came from:

```sh
gh attestation verify oci://ghcr.io/rafal-zelek/motortown-mod-federation/mtpm@sha256:707aac73b804514121786fe9f028371470e2254e4731d0c99bdacac5b606d98a \
  --repo rafal-zelek/motortown-mod-federation
gh attestation verify motortown-federation-darwin-arm64.tar.gz --repo rafal-zelek/motortown-mod-federation
```

Both exit with status 0 for release `v0.0.1-rc.8`.

## Kubernetes

1. Make `motortown.toml` and `motortown.lock` with `mtpm add` in a copy of the server.
   With the server program in the copy, `mtpm` can check that it loads UE4SS.
2. Set `target.root` to the path of the game volume in the pod, such as `/game`.
3. Put both files in a ConfigMap and add an init container:

```yaml
initContainers:
  - name: mtpm
    image: ghcr.io/rafal-zelek/motortown-mod-federation/mtpm@sha256:<digest>
    args: [install, --locked, --file, /profile/motortown.toml]
    securityContext:
      runAsUser: 1000 # the user of the game server
      runAsNonRoot: true
      readOnlyRootFilesystem: true
    volumeMounts:
      - { name: profile, mountPath: /profile, readOnly: true }
      - { name: game, mountPath: /game }
      - { name: tmp, mountPath: /tmp }
```

4. Set `WINEDLLOVERRIDES="version=n,b"` on the game container. Add to an existing value
   with `;`.

## Get these right

- **Order.** A container that downloads the game must run before `mtpm`.
- **User.** Run `mtpm` as the user of the game. Only that user may have access to
  `/game/.mtpm`, so do not set `fsGroup` on the game volume. Otherwise `mtpm` stops with
  `must be private and owned by the current user`.
- **One at a time.** The game must not run while `mtpm` works. Use the `Recreate`
  strategy for a Deployment.
- **Fixed path.** `mtpm` remembers the path of the settings file. Another path gives
  `target ownership belongs to profile`.
- **Scan results.** Decide them when you run `mtpm add --allow ...`. The decision is in
  the two files, and `--locked` never asks. [More](mtpm.md#virus-scan-results)
- **New `mtpm` version.** Run `mtpm install` with it once and deploy the new lock file.
  Until then every start uses the network.

## Network

| Host | When |
| --- | --- |
| `github.com`, `*.githubusercontent.com` | downloading locked mods and UE4SS |
| `api.github.com` | `add`, `update`, `install` without `--locked`; commit snapshots |
| `tuf-repo-cdn.sigstore.dev` | commands without `--locked`; [optional](security-model.md#sigstore-keys) |
| `*.blob.core.windows.net` | commit snapshots |
| `www.virustotal.com` | only with a VirusTotal key |

A start with nothing to change uses none of them. The image has no password store, so
pass `MOTORTOWN_GITHUB_TOKEN` or `MOTORTOWN_VT_API_KEY` as environment variables if you
need them.

A locked install that stops with `is unknown to` needs newer Sigstore keys: use a newer
image, or pass `--trusted-root`.
