# Recipe reference

The recipe is `creator-release.toml`, in the root of your mod's repository. It
says what your mod is called, what it needs and which settings it has.

- [A complete recipe](#a-complete-recipe)
- [`[mod]`](#mod)
- [`[compatibility]`](#compatibility)
- [`[entrypoints]`](#entrypoints)
- [`[features]`](#features)
- [`[config]`](#config)
- [`[native_reload]`](#native_reload)
- [Several mods](#several-mods)
- [Which files go into the mod](#which-files-go-into-the-mod)

## A complete recipe

You can copy this whole block. Lines marked "optional" can be left out.

```toml
[mod]
id = "you.hello-mod"             # unique name, never change it
name = "Hello Mod"               # name for people
version = "0.1.0"                # raise it for every release
target = "dedicated"             # or "client", or both: see below
repository = "you/hello-mod"     # your GitHub owner/repository
license = "MIT"                  # optional
replaces = ["HelloMod"]          # optional: old UE4SS mod folder of this mod

[compatibility]
mod_loader = "1.x"               # always set this, or the mod never starts
game_builds = ["0.7.21-B1194"]   # optional: builds you tested
# client_exes = ["<SHA-256>"]    # optional, client mods only: game EXEs you tested

[entrypoints]
lua = "Scripts/main.lua"         # the file that starts first, inside mod/

[features]                       # optional: on/off switches
count_starts = { type = "boolean", default = false }

[config]                         # optional: settings
message = { type = "string", default = "Hello from Lua" }
interval_seconds = { type = "integer", default = 60, min = 1, max = 3600 }
```

Fields that are not on this page are errors.

## `[mod]`

What the mod is called and where it lives. The least you need:

```toml
[mod]
id = "you.hello-mod"
name = "Hello Mod"
version = "0.1.0"
target = "dedicated"
repository = "you/hello-mod"
```

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `id` | string | required | Unique name. Lowercase letters, digits, `.`, `_`, `-`; starts with a letter or digit. Do not change it later. |
| `name` | string | required | Name for people. |
| `version` | string | required | `X.Y.Z`. No `-rc.1` here: test releases get that from the [tag](mtmod.md#versions-and-tags). |
| `target` | string or list | `"dedicated"` | Where the mod runs. See [`target`](#target). |
| `repository` | string | Git remote `origin` | GitHub `owner/repository` or its `https://` address. |
| `license` | string | none | Such as `"MIT"`. |
| `replaces` | list of strings | none | Old UE4SS mod folders this mod takes over from. |

### `target`

`"dedicated"` is the dedicated server. `"client"` is the game on a player's PC.
**Nobody has run the client path in the real game yet.**

```toml
[mod]
target = "client"
```

For a mod that runs in both:

```toml
[mod]
target = ["dedicated", "client"]
```

`mtpm` refuses a mod that is not for the target in the settings file. The first
name in the list also names the package: `dedicated.zip` here. Keep it first in
later versions. In Lua, [`mtmod_context.target`](lua-api.md#target) says where the
mod runs. Adding a target needs a bigger version step, like
[`game_builds`](#compatibility).

### `replaces`

Use it if your mod used to be a plain UE4SS mod in `ue4ss/Mods/<Name>/`. `mtpm`
then refuses to install while the old copy is still enabled, so the mod cannot
run twice.

```toml
[mod]
replaces = ["HelloMod", "HelloModDev"]
```

At most 16 names, of letters, digits, `_`, `-` and inner `.`. Names of mods that
ship with UE4SS are not allowed.

## `[compatibility]`

What the mod needs.

```toml
[compatibility]
mod_loader = "1.x"
game_builds = ["0.7.21-B1194"]
```

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `mod_loader` | string | none | Version range of the Lua host. Use `"1.x"`. |
| `game_builds` | list of strings | none | Game builds you tested, such as `["0.7.21-B1194"]`. |
| `client_exes` | list of strings | none | SHA-256 of each `MotorTown-Win64-Shipping.exe` you tested. Only for a mod with target `"client"`. |

**Always set `mod_loader`.** Without it the mod is installed but never started,
and nothing warns you.

`game_builds` is information for the server owner. Other builds give a note, not
an error, unless the owner turned on strict checks.

`client_exes` does the same for the game client. `mtpm` measures the player's EXE,
so the player sets nothing. If it is not in the list, `mtpm` prints its SHA-256 in a
note. Get the value in PowerShell, in the game folder:

```powershell
(Get-FileHash MotorTown\Binaries\Win64\MotorTown-Win64-Shipping.exe).Hash
```

```toml
[compatibility]
mod_loader = "1.x"
client_exes = ["3F0A...the 64 characters from above..."]
```

Any change to `game_builds` or `client_exes`, also adding a build, needs a bigger version step:
`0.1.0` to `0.2.0`, or `1.0.0` to `2.0.0`. The same goes for `mod_loader`, except
that a wider range needs only `1.0.0` to `1.1.0`. The release fails otherwise and
tells you which version it needs.

## `[entrypoints]`

Which files start the mod.

```toml
[entrypoints]
lua = "Scripts/main.lua"
```

With a DLL in `mod/native/`:

```toml
[entrypoints]
lua = "Scripts/main.lua"
native = "native/sample.dll"
```

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `lua` | string | required | The Lua file that starts first. Path inside the mod folder, same upper and lower case. |
| `native` | string | none | A DLL that your Lua code loads. See [native libraries](lua-api.md#native-libraries). |

No part of either path may start with a dot. A mod can have one DLL. `mtmod bundle`
refuses any other `.dll` in the folder.

## `[features]`

On/off switches that the server owner sets in `motortown.toml`.

```toml
[features]
count_starts = { type = "boolean", default = false }
```

In Lua: [`mtmod_context.features.count_starts`](lua-api.md#features).

| Option | Value |
| --- | --- |
| `type` | required, always `"boolean"` |
| `default` | required, `true` or `false` |

Names follow the same rule as `id`.

## `[config]`

Settings for the server owner. Your code reads them from
[`mtmod_context.config`](lua-api.md#config). One of each type:

```toml
[config]
message = { type = "string", default = "Hello from Lua" }
loud = { type = "boolean", default = true }
price_factor = { type = "number", default = 1.5, min = 0.1, max = 10 }

[config.timer]
seconds = { type = "integer", default = 60, min = 1, max = 3600 }
```

The last one is `mtmod_context.config.timer.seconds` in Lua.

| Option | Value |
| --- | --- |
| `type` | required: `"string"`, `"boolean"`, `"integer"` or `"number"` |
| `default` | required, a value of that type |
| `min`, `max` | optional, for `integer` and `number` only |

Tables can be nested. Lists are not supported. `mtpm` refuses a value of the wrong
type or outside `min` and `max`, so your code does not have to check.

## `[native_reload]`

Only for a mod with a DLL that must change without a server restart.

```toml
[entrypoints]
lua = "Scripts/main.lua"
native = "native/sample.dll"

[native_reload]
contract = "stateless-sampler-v1"
symbol = "exported_function"
```

| Field | Value |
| --- | --- |
| `contract` | required, always `"stateless-sampler-v1"` |
| `symbol` | required, the exported C function |

You promise that the function keeps no state, threads or pointers after it
returns. [Details](../runtime/README.md)

## Several mods

Mods of one repository are released together: one version, one tag and one
release asset with a package for each. Instead of `[mod]`, write the version
once at the top and one `[[mods]]` table per mod. The tables of a mod follow it
as `[mods.compatibility]`, `[mods.entrypoints]` and so on.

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

The files of each mod are in a folder named by its `id`, and nothing else may
be in the build:

```text
build/
├── you.dash-dimmer/Scripts/main.lua
└── you.cargo-checklist/Scripts/main.lua
```

```sh
mtmod bundle ./build --output dist
```

Every release gives each mod the new version, also one that did not change. The
package of a mod has its `id` as path, so a server owner picks one by adding it
to the address: `https://github.com/you/mods/you.dash-dimmer@latest`.

To turn a repository with one `[mod]` into a list, add `package_path` to that
mod, with the first name of its `target`, such as `package_path = "client"`.
Without it the release fails, because installed servers know the mod by that
path.

## Which files go into the mod

Everything in the folder you give to `mtmod bundle`, and nothing else.

```sh
mtmod bundle ./mod --output dist
```

The file name `mtmod-runtime.json` is reserved at the top level.

A `[mod]` or `[[mods]]` recipe cannot name mods that a mod depends on. An older
recipe format, with `[release]` and `[[packages]]`, can. See
[older formats](mtmod.md#older-formats).
