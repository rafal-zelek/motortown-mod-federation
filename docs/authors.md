# Write a mod

After this page, server owners can install your mod from GitHub.

You need Git, [uv](https://docs.astral.sh/uv/), a C++ compiler, OpenSSL 3 and the
[GitHub CLI](https://cli.github.com/). On macOS, run `brew install openssl`: the
built-in one cannot make the key.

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

## Set up publishing, once

5. Make a signing key and the public file for it, `keyring.json`. Put your own
   repository in the first line.
   ```sh
   REPO=you/hello-mod
   openssl genpkey -algorithm ed25519 -out signing-key.pem
   pub() { openssl pkey -in signing-key.pem -pubout -outform DER | tail -c 32; }
   cat > keyring.json <<EOF
   {"revision": 1, "keys": [{
     "id": "$(pub | openssl dgst -sha256 -r | cut -d' ' -f1)",
     "publicKey": "$(pub | openssl base64 -A)",
     "repository": "https://github.com/$REPO",
     "status": "active", "introducedRevision": 1
   }]}
   EOF
   ```

   Back up `signing-key.pem` and never commit it. The example's `.gitignore`
   already leaves it out.

6. Put the mod on GitHub and give GitHub the key.
   ```sh
   git init -b main && git add . && git commit -m "First version"
   gh repo create "$REPO" --public --source . --push
   gh secret set MTMOD_SIGNING_KEY_PEM < signing-key.pem
   ```

### Optional: a VirusTotal scan

`mtpm` stops when a mod has no scan result, and the server owner has to accept that
first. To spare them this, let VirusTotal scan your mod. Make a free account on
[virustotal.com](https://www.virustotal.com), copy the API key from your profile, and
store it. The command asks for the key.

```sh
gh secret set VT_API_KEY
```

Every release is then uploaded to VirusTotal, where others can download it. This
cannot be undone. The result is signed with the release and shown in its notes.

## Publish

7. Publish a test release.
   ```sh
   gh workflow run release.yml -f tag=v0.1.0-rc.1
   ```

   Install it on a test server with
   `mtpm add https://github.com/you/hello-mod@0.1.0-rc.1`
   ([how](operators.md)).

8. Publish the same files as the final release. `@latest` now finds it.
   ```sh
   gh workflow run release.yml -f tag=v0.1.0 -f promote-from=v0.1.0-rc.1
   ```

For the next version, raise `version` in the recipe, push, and repeat steps 7
and 8 with the new number.

More: [release workflow](github-actions.md), [mtmod](mtmod.md),
[error messages](troubleshooting.md).
