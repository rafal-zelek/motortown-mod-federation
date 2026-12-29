# Install a mod on your server

You need the mod's GitHub address. The examples use `you/hello-mod`; put the real
one in its place.

Stop the server first. The commands are for Linux; see [Windows](#on-windows).

1. Go to the server folder, the one that contains `MotorTown/`.
   ```sh
   cd /path/to/server
   ```
2. Download the installer, `mtpm`.
   ```sh
   curl -L https://github.com/rafal-zelek/motortown-mod-federation/releases/download/v0.0.1-rc.3/motortown-federation-linux-amd64.tar.gz | tar -xz --strip-components=1 motortown-federation-linux-amd64/mtpm
   ```
3. Create the settings file, `motortown.toml`.
   ```sh
   ./mtpm init
   ```
4. Download the author's public key.
   ```sh
   curl -fLO https://raw.githubusercontent.com/you/hello-mod/main/keyring.json
   ```
5. Install the mod. The last line must be `Restart required: package files changed`.
   ```sh
   ./mtpm add https://github.com/you/hello-mod@latest --keyring keyring.json
   ```
   `mtpm` shows what VirusTotal says about the mod, with a link. If a scanner flags
   it, or nobody scanned it, `mtpm` stops and prints what to add to the command if
   you want the mod anyway. [More](mtpm.md#virus-scan-results)
6. Start the server. Under Wine or Proton, set this for it, or no mod starts:
   ```sh
   export WINEDLLOVERRIDES="version=n,b"
   ```
   If you already set `WINEDLLOVERRIDES`, add `;version=n,b` to the end of its value.

The mod's messages are in `UE4SS.log`.

## Change settings

Edit `motortown.toml`. The mod's page lists its options.

```toml
[dependencies."you.hello-mod".config]
interval_seconds = 30
```

Apply it, then restart the server.

```sh
./mtpm install --keyring keyring.json
```

## Update or remove

Stop the server first.

```sh
./mtpm update --check --keyring keyring.json                  # what is new?
./mtpm update you.hello-mod --to 0.2.0 --keyring keyring.json
./mtpm remove you.hello-mod --keyring keyring.json
```

## What is on disk now

| Path | What it is |
| --- | --- |
| `motortown.toml`, `motortown.lock` | your settings and the exact versions installed; back up both |
| `mtmod/mods/` | the mods; do not edit |
| `mtmod/data/` | files the mods save; back this up |
| `MotorTown/Binaries/Win64/ue4ss/` | UE4SS, the mod loader, installed for you |
| `MotorTown/Binaries/Win64/version.dll` | starts UE4SS together with the server |

## On Windows

In step 2, download `motortown-federation-windows-amd64.zip` from the
[releases page](https://github.com/rafal-zelek/motortown-mod-federation/releases)
and put `mtpm.exe` in the server folder. In PowerShell, type `curl.exe`, not `curl`.

## It stopped with an error

Find the message in [Troubleshooting](troubleshooting.md). For everything else, see
[mtpm](mtpm.md) and [Containers](containers.md).
