# Recipe

Every field of `creator-release.toml`, the file in the root of your repository that says
what your mod is, needs and lets the operator set.

- [A complete recipe](#a-complete-recipe)
- [`[mod]`](#mod)
- [`[compatibility]`](#compatibility)
- [`[entrypoints]`](#entrypoints)
- [`[features]` and `[config]`](#features-and-config)
- [`[native_reload]`](#native_reload)
- [Several mods](#several-mods)
- [What goes into the mod](#what-goes-into-the-mod)

## A complete recipe

```toml
[mod]
id = "you.hello-mod"             # never change it
name = "Hello Mod"
version = "0.1.0"                # raise it for every release
target = "dedicated"
repository = "you/hello-mod"
license = "MIT"                  # optional
replaces = ["HelloMod"]          # optional

[compatibility]
mod_loader = "1.x"               # without it the mod never starts
game_builds = ["0.7.21-B1194"]   # optional

[entrypoints]
lua = "Scripts/main.lua"

[features]                       # optional
count_starts = { type = "boolean", default = false }

[config]                         # optional
message = { type = "string", default = "Hello from Lua" }
interval_seconds = { type = "integer", default = 60, min = 1, max = 3600 }
```

Unknown fields are errors.

## `[mod]`

| Field | Meaning |
| --- | --- |
| `id` | required; lowercase letters, digits, `.`, `_`, `-`. Keep it for the life of the mod |
| `name` | required |
| `version` | required, `X.Y.Z`. Test releases get `-rc.N` from the [tag](mtmod.md#versions-and-tags) |
| `target` | `"dedicated"` (default), `"client"` or both |
| `repository` | GitHub `owner/repository`; default: the Git remote `origin` |
| `license` | such as `"MIT"` |
| `replaces` | folders of plain UE4SS mods that this mod takes over from, at most 16. `mtpm` refuses to install while UE4SS would still [load one](mtpm.md#old-copies-of-a-mod) |

### `target`

`"dedicated"` is the server. `"client"` is the game on a player's PC. Client mods were
not tested in the real game.

```toml
[mod]
target = ["dedicated", "client"]
```

The first name is also the name of the package, `dedicated.zip` here. Keep it first in
later versions. `mtpm` refuses a mod that is not for the operator's target.
[`mtmod_context.target`](lua-api.md#target) says where the mod runs. A client target
needs `mtmod` and `mtpm` v0.0.1-rc.8 or later.

## `[compatibility]`

| Field | Meaning |
| --- | --- |
| `mod_loader` | version range of the Lua host. Use `"1.x"` |
| `game_builds` | game builds you tested |
| `client_exes` | SHA-256 of each tested `MotorTown-Win64-Shipping.exe`; client mods only |

**Always set `mod_loader`.** A mod without it would be installed but never started, so
`mtmod validate` and `mtmod bundle` refuse it.

`game_builds` and `client_exes` only inform the operator, unless they run `mtpm` with
`--strict`. For `client_exes`, get the value in PowerShell (not run for this page):

```powershell
(Get-FileHash MotorTown\Binaries\Win64\MotorTown-Win64-Shipping.exe).Hash
```

A change of `[compatibility]` or `target`, also adding a build, needs a bigger version
step: `0.1.0` to `0.2.0`, or `1.0.0` to `2.0.0`. A wider `mod_loader` range alone needs
`0.2.0`, or `1.1.0` after `1.0.0`. The release fails otherwise and names the version:

```text
package you.hello-mod: compatibility contract changed (supportedRanges), requires version 0.2.0 or higher; bump the package version or restore the previous compatibility contract
```

## `[entrypoints]`

| Field | Meaning |
| --- | --- |
| `lua` | required; the file that starts first, as a path inside the mod folder. Case counts |
| `native` | a DLL that your Lua code loads with [`package.loadlib`](lua-api.md#packageloadlibpath-symbol) |

No part of a path may start with a dot. A mod can have one DLL. Any other
program file in the folder is refused, such as a `.dll`, `.exe` or `.asi`, or a file with
another name that starts like one.

```toml
[entrypoints]
lua = "Scripts/main.lua"
native = "native/sample.dll"
```

## `[features]` and `[config]`

Switches and settings that the operator changes in `motortown.toml`. Your code reads
[`mtmod_context.features`](lua-api.md#features) and
[`mtmod_context.config`](lua-api.md#config).

```toml
[features]
count_starts = { type = "boolean", default = false }

[config]
loud = { type = "boolean", default = true }
price_factor = { type = "number", default = 1.5, min = 0.1, max = 10 }

[config.timer]
seconds = { type = "integer", default = 60, min = 1, max = 3600 }
```

A feature is a `boolean` with a `default`. A setting is a `string`, `boolean`, `integer`
or `number` with a `default`; numbers can have `min` and `max`. Tables can be nested,
lists are not supported. `mtpm` refuses a wrong type or value.

## `[native_reload]`

Lets a changed DLL load without a server restart, when the operator has hot reload on.

```toml
[native_reload]
contract = "stateless-sampler-v1"
symbol = "exported_function"
```

Both are required. `symbol` is the exported C function. You promise that it keeps no
state, threads or pointers after it returns. [Details](../runtime/README.md#native-reload)

## Several mods

Mods of one repository are released together: one version, one tag and one release asset
with a package for each. Instead of `[mod]`, write the version once at the top and one
`[[mods]]` table per mod. The tables of a mod follow it as `[mods.compatibility]`,
`[mods.entrypoints]` and so on.

```toml
version = "1.0.0"                # of every mod
repository = "you/mods"          # optional: defaults to the Git remote origin

[[mods]]
id = "you.dash-dimmer"
name = "Dash Dimmer"
target = "client"

[mods.compatibility]
mod_loader = "1.x"

[mods.entrypoints]
lua = "Scripts/main.lua"

[[mods]]
id = "you.cargo-checklist"
name = "Cargo Checklist"
target = "client"

[mods.compatibility]
mod_loader = "1.x"

[mods.entrypoints]
lua = "Scripts/main.lua"
```

The files of each mod are in a folder named by its `id`, and nothing else may be in the
build:

```text
build/
├── you.dash-dimmer/Scripts/main.lua
└── you.cargo-checklist/Scripts/main.lua
```

```sh
mtmod bundle ./build --output dist
```

Every release gives each mod the new version, also one that did not change. The package
of a mod has its `id` as path, so an operator picks one by adding it to the address:
`https://github.com/you/mods/you.dash-dimmer@latest`.

To turn a repository with one `[mod]` into a list, add `package_path` to that mod, with
the first name of its `target`, such as `package_path = "client"`. Without it the release
fails, because installed servers know the mod by that path.

## What goes into the mod

Everything in the folder you give to `mtmod bundle`, and nothing else. The name
`mtmod-runtime.json` is reserved at the top level.

A `[mod]` or `[[mods]]` recipe cannot name mods that a mod depends on. For dependencies
there are [other formats](mtmod.md#other-recipe-formats).
