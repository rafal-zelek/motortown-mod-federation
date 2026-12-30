# Write a mod

After this page, server owners can install your mod from GitHub.

You need Git, [uv](https://docs.astral.sh/uv/), a C++ compiler and the
[GitHub CLI](https://cli.github.com/).

## Make it

1. Copy the example.
   ```sh
   git clone https://github.com/rafal-zelek/motortown-mod-federation
   cp -R motortown-mod-federation/examples/hello-mod hello-mod
   cd hello-mod
   ```

2. Edit `creator-release.toml`, the recipe. Set `id`, `name` and `repository`.
   [All fields](recipe.md)
   ```toml
   [mod]
   id = "you.hello-mod"
   name = "Hello Mod"
   version = "0.1.0"
   target = "dedicated"
   repository = "you/hello-mod"
   ```

3. Write your code in `mod/Scripts/main.lua`. [Lua API](lua-api.md)
   ```lua
   local config = mtmod_context.config

   LoopInGameThreadWithDelay(config.interval_seconds * 1000, function()
       print("[hello-mod] " .. config.message .. "\n")
   end)
   ```

4. Test it without the game.
   ```sh
   uv run --with lupa python ../motortown-mod-federation/runtime/tests/run.py \
     --mod-dist mod --mod-recipe creator-release.toml
   ```

   ```text
   Mod you.hello-mod: loaded, 1 registrations, reloaded and unloaded cleanly
   ```

   This does not check what the mod does in the game.

## Put it on GitHub

5. Use the repository that you named in the recipe. It must be public: `mtpm` does
   not install from private ones.
   ```sh
   git init -b main && git add . && git commit -m "First version"
   gh repo create you/hello-mod --public --source . --push
   ```

There are no signing keys to set up. GitHub [attests](trust.md) each release.

### Optional: a VirusTotal scan

`mtpm` stops when a mod has no scan result, and the server owner has to accept that
first. To spare them this, let VirusTotal scan your mod. Make a free account on
[virustotal.com](https://www.virustotal.com), copy the API key from your profile, and
store it. The command asks for the key.

```sh
gh secret set VT_API_KEY
```

Every release is then uploaded to VirusTotal, where others can download it. This
cannot be undone. The result becomes part of the release and is shown in its notes.

## Publish

6. Publish a test release.
   ```sh
   gh workflow run release.yml -f tag=v0.1.0-rc.1
   ```

   Install it on a test server with
   `mtpm add https://github.com/you/hello-mod@0.1.0-rc.1`
   ([how](operators.md)).

7. Publish the same files as the final release. `@latest` now finds it.
   ```sh
   gh workflow run release.yml -f tag=v0.1.0 -f promote-from=v0.1.0-rc.1
   ```

For the next version, raise `version` in the recipe, push, and repeat steps 6
and 7 with the new number.

A mod for the game client can also have a [catalog](catalog.md): one file with
the names, descriptions and screenshots that a player's launcher shows.
`mtmod catalog` writes the release into it when you raise the version.

More: [release workflow](github-actions.md), [mtmod](mtmod.md),
[error messages](troubleshooting.md).
