# MotorTown Mod Federation

**What is it?** A tool called `mtpm` that installs mods on a Motor Town dedicated
server. A second tool, `mtmod`, is for people who make mods.

**What is it for?** Adding, updating and removing server mods with one command each.
Players do not have to install anything.

**Why not copy the files by hand?**

- You do not have to set up UE4SS, the program that loads mods. `mtpm` does it.
- It checks that a mod really comes from its author and was not changed on the way.
- If an install fails, the server stays as it was.
- Your settings are in one file, and updates do not overwrite them.
- Removing a mod removes its files, but keeps the data it saved.

It works only with mods published for it. Other mods you still copy by hand.

## Install a mod

You must be able to run programs on the computer where the server is. If your
hosting only lets you upload files, ask your host for help.

The example mod repairs company vehicles automatically, at the game's normal price.
It is a test version. These steps are for Windows; on Linux, read
[the differences](#on-linux) first.

1. **Stop the server.**
2. **Open PowerShell in the server folder**, the one that contains the folder
   `MotorTown`. If you installed the server with Steam, right-click it in your
   library and choose *Manage > Browse local files*. Then click the address bar of
   that window, type `powershell` and press Enter.
3. **Download `mtpm`.** Paste both lines:
   ```powershell
   curl.exe -LO https://github.com/rafal-zelek/motortown-mod-federation/releases/download/v0.0.1-rc.3/motortown-federation-windows-amd64.zip
   tar -xf motortown-federation-windows-amd64.zip --strip-components=1 motortown-federation-windows-amd64/mtpm.exe
   ```
   `mtpm.exe` is now in the server folder. You can also take it out of the ZIP on the
   [releases page](https://github.com/rafal-zelek/motortown-mod-federation/releases).
4. **Create the settings file.** You do this only once.
   ```powershell
   .\mtpm.exe init
   ```
   It prints nothing. The file `motortown.toml` is now in the folder.
5. **Choose whose mods you trust.** This downloads the author's public key, which
   `mtpm` uses to check that the mod is really theirs.
   ```powershell
   curl.exe -fLO https://raw.githubusercontent.com/rafal-zelek/motortown-companion/main/release/federation/keyring.json
   ```
   The file `keyring.json` is now in the folder. A mod can do anything the game
   server can do on that computer, so install only mods from authors you trust.
6. **Install the mod.**
   ```powershell
   .\mtpm.exe add https://github.com/rafal-zelek/motortown-companion/dedicated@1.0.0-rc.1 --feature auto_repair=true --keyring keyring.json
   ```
   It prints a few notes, which are normal. The last line must be
   `Restart required: package files changed`.
7. **Start the server** as usual. To check the mod, open
   `mtmod\data\rafal.production-export\production-probe.log`. It has a line with
   `start` and a line with `auto-repair enabled`.

For other mods, use the address and key from the mod's page. Do not replace
`keyring.json` with a second author's key;
[add it to the file](docs/mtpm.md#mods-from-several-authors).

### Update or remove a mod

Stop the server first and start it again afterwards. For an update, replace `1.0.0`
with the new version number from the mod's page.

```powershell
# Update
.\mtpm.exe update rafal.production-export --to 1.0.0 --keyring keyring.json
# Remove
.\mtpm.exe remove rafal.production-export --keyring keyring.json
```

### On Linux

- In step 3, use this instead:
  ```sh
  curl -L https://github.com/rafal-zelek/motortown-mod-federation/releases/download/v0.0.1-rc.3/motortown-federation-linux-amd64.tar.gz | tar -xz --strip-components=1 motortown-federation-linux-amd64/mtpm
  ```
- Type `./mtpm` instead of `.\mtpm.exe`, and `curl` instead of `curl.exe`.
- Before the server starts under Wine, run `export WINEDLLOVERRIDES="dwmapi=n,b"` in
  the same terminal or start script. Without it, no mod runs.

### Something went wrong

- **`trusted release source is required`**: add `--keyring keyring.json` to the
  command.
- **`unknown signing key for ...`**: `keyring.json` does not have this author's key.
  Get it from the mod's page.
- **`no signed release matches ...`**: that version does not exist. Check the number
  after `@`. `@latest` does not find test versions.
- **`existing ... does not match pinned UE4SS 4.0.0`**: another version of UE4SS is
  already there. Move `dwmapi.dll` and the folder `ue4ss` out of
  `MotorTown\Binaries\Win64` and repeat step 6. Mods inside that folder stop working.
- **`GitHub HTTP status 403`**: GitHub allows only a limited number of requests per
  hour. Wait an hour and try again.
- **No error, but the mod does nothing**: look for `UE4SS.log` in
  `MotorTown\Binaries\Win64\ue4ss`. If it is missing, check the folder from step 2
  and, on Linux, the Wine setting.

For any other message, see [Troubleshooting](docs/troubleshooting.md).

## Make a mod

Mods are written in Lua. This one writes a message to `UE4SS.log` every minute.

1. [Download this project](https://github.com/rafal-zelek/motortown-mod-federation/archive/refs/heads/main.zip)
   and copy the folder `examples/hello-mod` out of the ZIP.
2. Replace the contents of `mod/Scripts/main.lua` with this:
   ```lua
   local config = mtmod_context.config

   LoopInGameThreadWithDelay(config.interval_seconds * 1000, function()
       print("[hello-mod] " .. config.message .. "\n")
   end)
   ```
3. In `creator-release.toml`, change `you` to your GitHub name in `id` and
   `repository`. Under `[config]`, change `Hello from Lua` to your own message.
4. Publish it on GitHub, because `mtpm` installs mods only from there. Follow
   [Write a mod](docs/authors.md#set-up-publishing-once) from step 5. Then install
   it like any other mod.

## More

- Server owners: [settings and backups](docs/operators.md), [all commands](docs/mtpm.md),
  [containers](docs/containers.md)
- Mod authors: [full guide](docs/authors.md), [Lua functions](docs/lua-api.md),
  [`creator-release.toml`](docs/recipe.md), [publishing](docs/github-actions.md),
  [`mtmod`](docs/mtmod.md)
- How it works: [keys](docs/trust.md), [security](docs/security-model.md),
  [mod loader](runtime/README.md)
- [MIT license](LICENSE)
