# Recipe reference

The recipe is `creator-release.toml`, in the root of your mod's repository. It
says what your mod is called, what it needs and which settings it has.

- [`[mod]`](#mod)
- [`[compatibility]`](#compatibility)
- [`[entrypoints]`](#entrypoints)
- [`[features]`](#features)
- [`[config]`](#config)
- [`[native_reload]`](#native_reload)
- [Which files go into the mod](#which-files-go-into-the-mod)

The smallest recipe that works:

```toml
[mod]
id = "you.hello-mod"
name = "Hello Mod"
version = "0.1.0"
target = "dedicated"
repository = "you/hello-mod"

[compatibility]
mod_loader = "1.x"

[entrypoints]
lua = "Scripts/main.lua"
```

Unknown fields are errors. A full recipe is in the
[example mod](../examples/hello-mod/creator-release.toml).

## `[mod]`

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `id` | string | required | Unique name. Lowercase letters, digits, `.`, `_`, `-`; starts with a letter or digit. Do not change it later. |
| `name` | string | required | Name for people. |
| `version` | string | required | `X.Y.Z`. No `-rc.1` here: test releases get that from the [tag](mtmod.md#versions-and-tags). |
| `target` | string | required | Always `"dedicated"`. |
| `repository` | string | Git remote `origin` | GitHub `owner/repository` or its `https://` address. |
| `license` | string | none | Such as `"MIT"`. |
| `replaces` | list of strings | none | Old UE4SS mod folders this mod takes over from. |

### `replaces`

Use it if your mod used to be a plain UE4SS mod in `ue4ss/Mods/<Name>/`. `mtpm`
then refuses to install while the old copy is still enabled, so the mod cannot
run twice.

```toml
replaces = ["HelloMod", "HelloModDev"]
```

At most 16 names, of letters, digits, `_`, `-` and inner `.`. Names of mods that
ship with UE4SS are not allowed.

## `[compatibility]`

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `mod_loader` | string | none | Version range of the Lua host. Use `"1.x"`. |
| `game_builds` | list of strings | none | Game builds you tested, such as `["0.7.21-B1194"]`. |

**Always set `mod_loader`.** Without it the mod is installed but never started,
and nothing warns you.

`game_builds` is information for the server owner. Other builds give a note, not
an error, unless the owner turned on strict checks.

Any change to `game_builds`, also adding a build, needs a bigger version step:
`0.1.0` to `0.2.0`, or `1.0.0` to `2.0.0`. The same goes for `mod_loader`, except
that a wider range needs only `1.0.0` to `1.1.0`. The release fails otherwise and
tells you which version it needs.

## `[entrypoints]`

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `lua` | string | required | The Lua file that starts first. Path inside the mod folder, same upper and lower case. |
| `native` | string | none | A DLL that your Lua code loads. See [native libraries](lua-api.md#native-libraries). |

No part of either path may start with a dot.

## `[features]`

On/off switches for the server owner. Your code reads them from
`mtmod_context.features`.

```toml
[features]
count_starts = { type = "boolean", default = false }
```

| Option | Value |
| --- | --- |
| `type` | required, always `"boolean"` |
| `default` | required, `true` or `false` |

Names follow the same rule as `id`.

## `[config]`

Settings for the server owner. Your code reads them from `mtmod_context.config`.

```toml
[config]
message = { type = "string", default = "Hello from Lua" }

[config.timer]
seconds = { type = "integer", default = 60, min = 1, max = 3600 }
```

The second one is `mtmod_context.config.timer.seconds` in Lua.

| Option | Value |
| --- | --- |
| `type` | required: `"string"`, `"boolean"`, `"integer"` or `"number"` |
| `default` | required, a value of that type |
| `min`, `max` | optional, for `integer` and `number` only |

Tables can be nested. Lists are not supported. `mtpm` refuses a value of the wrong
type or outside `min` and `max`, so your code does not have to check.

## `[native_reload]`

Only for a mod with a DLL that must change without a server restart.

| Field | Value |
| --- | --- |
| `contract` | required, always `"stateless-sampler-v1"` |
| `symbol` | required, the exported C function |

You promise that the function keeps no state, threads or pointers after it
returns. [Details](../runtime/README.md)

## Which files go into the mod

Everything in the folder you give to `mtmod bundle`, and nothing else. For the
example that is `mod/`. The file name `mtmod-runtime.json` is reserved at the top
level.

A `[mod]` recipe holds one mod and cannot name other mods it depends on. An older
recipe format, with `[release]` and `[[packages]]`, can. See
[older formats](mtmod.md#older-formats).
