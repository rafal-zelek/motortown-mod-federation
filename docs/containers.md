# Containers and Kubernetes

- [Whole server in one file](#whole-server-in-one-file): Docker Compose, the simplest way
- [Images](#images)
- [Kubernetes](#kubernetes), with a lock file

## Whole server in one file

[`compose.yaml`](../examples/compose/compose.yaml) is a dedicated server with mods. Copy
that one file into an empty folder. It runs three services in order:

| Service | Does | Then |
| --- | --- | --- |
| `download` | gets or updates the server with [SteamCMD](https://github.com/steamcmd/docker) | exits |
| `mtpm` | installs UE4SS and the listed mods | exits |
| `server` | runs the game under WineHQ 11.0, in an image built from the file | stays |

A step starts only if the one before it succeeded.

**What was run, and what was not.** The server has not been started from this file.

| Part | State |
| --- | --- |
| `docker compose config`, Dockerfile check | pass |
| `mtpm`: install, change a version, remove, add, mod data kept | run with the real image and mod |
| image's Wine install commands | run in a `debian` container; the image itself was not built |
| `DedicatedServerConfig.json` step | its `jq` commands run on the game's own sample file, outside the container |
| start command, `-DediConfig`, settings keys, save folder | from the `ReadMe.txt` and sample that ship with the server; not run |
| Steam download | **not run**: needs a Steam account, and SteamCMD crashed under QEMU on an Apple Silicon Mac |
| server under Wine | **not run**: no game files, and Wine aborted under the same emulation |
| branch name, branch password, anonymous login | **not verified**: taken from community projects |
| `-DediConfig` path under Wine (`Z:\config\…`) | **not verified** |

Use an x86-64 Linux machine. The file does not work on an Apple Silicon Mac.

### Start

You need Docker with Compose 2.23.1 or newer, and several GB of disk.

1. In the file, set `STEAM_USER`, `STEAM_PASSWORD`, `SERVER_NAME` and `SERVER_PASSWORD`.
   Write a `$` in a value as `$$`. The file then holds your Steam password: keep it
   private.
2. Log in once, and enter the Steam Guard code when SteamCMD asks:

```sh
docker compose run --rm download
```

3. Start:

```sh
docker compose up -d
docker compose logs -f
```

Open UDP ports 7777 and 27015.

**Steam account.** Community projects report that anonymous login cannot download this
server (app `2223650`) and that the account must own the game. The server is on a
password-protected branch. If SteamCMD refuses the branch, change `STEAM_BRANCH`: those
projects use `test`, `test2` or `beta`, all with the password in the file.

**Server settings.** The server reads `DedicatedServerConfig.json` from the `config`
volume, outside the downloaded server, through `-DediConfig`. The first start makes it
from the game's sample, without the example admins and with the Host Web API off. Each
start writes the `SERVER_*` and `MAX_PLAYERS` values into it. To change other settings,
copy it out, edit it and copy it back:

```sh
docker compose cp server:/config/DedicatedServerConfig.json .
docker compose cp DedicatedServerConfig.json server:/config/
docker compose restart server
```

The server's `ReadMe.txt`, in the `game` volume, explains each setting. The server starts
even if it cannot read the file, so check what it read:

```sh
docker compose logs server | grep "Config:"
```

These commands were not run here.

### Mods

The list is at the end of `compose.yaml`, one line per mod:

```toml
[dependencies]
"rafal.production-export" = { version = "1.0.0-rc.5", source = "github:rafal-zelek/motortown-companion", package_path = "dedicated" }
```

The name on the left is the mod's ID. The mod here is a test release. Add a line, change
a version or delete a line, then:

```sh
docker compose down && docker compose up -d
```

| Change | Result |
| --- | --- |
| a new line | the mod is installed |
| another `version` | that version replaces the old one; nothing updates by itself |
| a deleted line | the mod is removed; its data in `mtmod/data/` stays |

Stop the server first, as above: `docker compose up` on a running server runs `download`
and `mtpm` again while the game runs. `down` keeps the volumes. **`down -v` deletes them,
with your world saves.** The saves are in the `game` volume, in
`MotorTown/Saved/SaveGames/Characters` and `Worlds`: back them up.

`down` and `up` also update the server itself. A game update can break a mod.

To change a mod's switches or settings, write that mod as a table instead of one line,
as in the [settings file](mtpm.md#settings-file). If the [virus scan](mtpm.md#virus-scan-results)
stops a mod, add the `security` table from that page: `--allow` cannot write into
`compose.yaml`. These two forms were not run here.

### Reproducibility

The file uses no lock file that you keep. `mtpm` writes `motortown.lock` into the `game`
volume, but it runs without `--locked`, so every start asks GitHub and needs the network
and `api.github.com`. Without it the server does not start. Versions are exact, so the
same list installs the same releases.

GitHub limits requests without a token to 60 per hour per network address. To pass one,
set `MOTORTOWN_GITHUB_TOKEN` in your shell before `up`. It is optional.

To pin hashes and start without the GitHub API, keep the settings file and the lock file
and run `install --locked`, [as for Kubernetes](#kubernetes).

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

Run `mtpm install --locked` before the game starts, so the server has exactly the mods
in your lock file.

No cluster was run for this section. `install --locked` was run on macOS with the two
files linked into a separate folder, as a ConfigMap mounts them.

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
