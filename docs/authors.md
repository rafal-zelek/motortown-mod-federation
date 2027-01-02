# Write a mod

After this page, server operators can install your mod from your GitHub repository.

You need Git, [uv](https://docs.astral.sh/uv/), a C++ compiler and the
[GitHub CLI](https://cli.github.com/).

## Copy the example

```sh
git clone https://github.com/rafal-zelek/motortown-mod-federation
cp -R motortown-mod-federation/examples/hello-mod hello-mod
cd hello-mod
```

## Change it

Set `id`, `name` and `repository` in `creator-release.toml`. [All fields](recipe.md)

```toml
[mod]
id = "you.hello-mod"
name = "Hello Mod"
version = "0.1.0"
target = "dedicated"
repository = "you/hello-mod"
```

Your code starts in `mod/Scripts/main.lua`. [Lua API](lua-api.md)

## Test it without the game

```sh
uv run --with lupa python ../motortown-mod-federation/runtime/tests/run.py \
  --mod-dist mod --mod-recipe creator-release.toml
```

The last two lines are your mod, with default settings and with every feature on:

```text
…
Mod you.hello-mod: loaded, 1 registrations, reloaded and unloaded cleanly
Mod you.hello-mod: loaded, 1 registrations, reloaded and unloaded cleanly
```

It loads, reloads and unloads the mod in an empty world. It does not tell you what the
mod does in the game.

## Add a DLL

A mod can ship one DLL for code that Lua cannot do. Copy
[Hello Native](../examples/hello-native/README.md) instead: it builds, loads and calls a
small one. [Hello Worker](../examples/hello-worker/README.md) adds a thread, and [Hello Rust SQLite](../examples/hello-rust-sqlite/README.md) is in
Rust. For what Lua and a DLL can pass to each other, see
[`package.loadlib`](lua-api.md#packageloadlibpath-symbol).

## Publish

The repository must be public. These `gh` commands were not run for this page.

```sh
git init -b main && git add . && git commit -m "First version"
gh repo create you/hello-mod --public --source . --push
```

Publish a test release, and install it on a test server with
`mtpm add https://github.com/you/hello-mod@0.1.0-rc.1`
([how](../README.md#install-a-mod-on-a-server)):

```sh
gh workflow run release.yml -f tag=v0.1.0-rc.1
```

Then publish the same files as the final release. `@latest` finds only final releases.

```sh
gh workflow run release.yml -f tag=v0.1.0 -f promote-from=v0.1.0-rc.1
```

For the next version, raise `version` in the recipe, push, and do both again.

GitHub [attests](security-model.md#the-attestation) each release; there is nothing to set up for that.

## Add a VirusTotal scan

Optional, but without a result every operator has to
[accept your mod by hand](mtpm.md#virus-scan-results). Get an API key on
[virustotal.com](https://www.virustotal.com) and store it as a repository secret:

```sh
gh secret set VT_API_KEY
```

Each release is then **uploaded to VirusTotal, where others can download it**. This
cannot be undone.

A mod for the game client can also have a [catalog](catalog.md): one file with
the names, descriptions and screenshots that a player's launcher shows.
`mtmod catalog` writes the release into it when you raise the version.

More: [release workflow](github-actions.md), [mtmod](mtmod.md),
[troubleshooting](troubleshooting.md).
