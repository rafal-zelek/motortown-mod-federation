# MotorTown Mod Federation

Install and publish mods for Motor Town dedicated servers. Mods are written in
Lua and run on the server only. Players install nothing. A mod can also be made
[for the game client](docs/recipe.md#target), but nobody has run one in the real
game yet.

There are two command-line tools: `mtpm` installs mods on a server, and `mtmod`
packs mods for release.

```text
author pushes a mod to GitHub
  -> GitHub Actions packs it, attests it and publishes a release
    -> server owner runs `mtpm add`
      -> the mod starts with the server
```

## Start here

- **I run a server.** [Install a mod](docs/operators.md): four commands.
- **I write mods.** [Write a mod](docs/authors.md): copy the
  [example mod](examples/hello-mod/README.md), change it, publish it.

Mods run with the same rights as the game server. Install only mods you trust.

## Reference

For server owners:

- [mtpm](docs/mtpm.md): commands, settings file, lock file
- [Containers and Kubernetes](docs/containers.md)

For mod authors:

- [Recipe](docs/recipe.md): every field of `creator-release.toml`
- [Lua API](docs/lua-api.md): what the host gives your mod
- [GitHub Actions](docs/github-actions.md): the release workflow
- [Mod catalog](docs/catalog.md): what a launcher shows about your client mods
- [Client API](docs/client-api.md): the Go package for launchers
- [mtmod](docs/mtmod.md): commands, versions

For both:

- [Troubleshooting](docs/troubleshooting.md): error messages and what to do
- [Trust](docs/trust.md): how `mtpm` knows where a mod came from
- [Security model](docs/security-model.md)
- [Runtime internals](runtime/README.md)

## Get the tools

Download them from the
[releases page](https://github.com/rafal-zelek/motortown-mod-federation/releases),
for Linux, macOS and Windows. Or build them with Go, from a clone of this
repository: `go install ./cmd/mtpm ./cmd/mtmod`.

[MIT license](LICENSE)
