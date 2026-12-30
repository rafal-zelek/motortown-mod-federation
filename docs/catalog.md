# Mod catalog

After this page your client mods have names, texts and screenshots that a launcher can
show.

`mtmod-catalog.json` in the root of your repository, on its default branch, tells
a player's launcher what to show for your mods: names, descriptions and
screenshots. It is optional, only mods with target `client` need it, and
`mtpm` does not read it. Launchers read it through the [client API](client-api.md) and
are not part of this repository. The exact format is the
[JSON Schema](../schemas/mtmod-catalog.schema.json).

## A minimal catalog

```json
{
  "catalog": 1,
  "name": "Night Shift Mods",
  "mods": [
    {
      "id": "you.dash-dimmer",
      "target": "client",
      "name": "Dash Dimmer",
      "summary": "Dims the dashboard lights when it gets dark.",
      "release": {
        "version": "1.0.0",
        "tag": "v1.0.0",
        "asset": "mtmod-federation.zip"
      },
      "testedBuilds": [
        "0.7.21-B1194"
      ]
    }
  ]
}
```

You can add `description`, `changes`, `icon`, `screenshots`, `tags`,
`homepage`, `changelog` and `translations` to a mod. The schema gives the
lengths and counts.

| Files and links | Rule |
| --- | --- |
| `icon` | PNG, square, 128 to 512 px, at most 256 KB |
| `screenshots` | at most 8; PNG or JPEG, 1280x720 to 3840x2160, at most 2 MB each |
| `changelog` | Markdown, at most 64 KB |
| paths | relative to the repository root; no `..`, `\`, `:`, `?`, `#`, `%` or leading `/`; the letter case must match |
| `homepage` | `https://github.com/<owner of this repository>/...` only |
| the catalog | UTF-8, at most 256 KB, at most 50 mods |

## The two commands

Raise the version in the recipe, then:

```sh
mtmod catalog
```

```text
you.dash-dimmer: release 1.0.0 (v1.0.0) -> 1.1.0 (v1.1.0)
Updated …/dash-dimmer/mtmod-catalog.json
```

It writes `release` and `testedBuilds` from the recipe and moves the release
it replaces to `previous`, which the launcher uses until the new one is
published. Your texts, images, extra fields and the order of keys stay. The file
is written with two-space indentation. A pre-release such as
`--tag v1.1.0-rc.1` changes nothing: only final releases are listed.

The first run creates the file and says which values to write. They start with
`TODO_FILL_`, and the check fails while one is left.

```sh
mtmod catalog --check
```

```text
mtmod-catalog.json is valid and matches the recipe
```

It checks the format, the files and their sizes, the links, and that the catalog
matches the recipe. When it does not match:

```text
mtmod-catalog.json is out of date:
  you.dash-dimmer: release.version is 1.0.0, the recipe gives 1.1.0
  you.dash-dimmer: release.tag is v1.0.0, the recipe gives v1.1.0
Run this in the root of the repository, then commit the file:
  mtmod catalog
```

A test release does not change the catalog. The check says so, and the release workflow
shows it as a notice:

```sh
mtmod catalog --check --tag v1.1.0-rc.1
```

```text
mtmod-catalog.json is valid and matches the recipe
Note: v1.1.0-rc.1 is a pre-release and the catalog lists only final releases. It points at v1.1.0: until that is published, players cannot install from this catalog.
```

`--check` uses no network. After publishing, `--online` also asks `github.com` (not its
API) if each release file in the catalog exists, and fails if one does not:

```sh
mtmod catalog --check --online
```

```text
mtmod-catalog.json names release files that do not exist, so players cannot install:
  https://github.com/you/dash-dimmer/releases/download/v1.1.0/mtmod-federation.zip
Publish the release, or name one that exists
```

Without a catalog it prints `No mtmod-catalog.json, nothing to check`. The
[release workflow](github-actions.md#the-mod-catalog) runs the check before it
publishes.

Both commands take `--file RECIPE` for a recipe elsewhere, `--version` to
override its version, and `--tag` if the release tag is not `v` and that
version. The owner for links comes from the Git remote `origin`, or from
`--owner`.

## What the launcher can trust

The catalog is presentation only. Anyone who can change the repository can write
anything into it, and GitHub attests none of it.

- **Decided by the attested release:** which mod and version gets installed, who
  built it, file hashes, the VirusTotal result and the game builds that count
  during installation. See the [security model](security-model.md).
- **The author's word:** every name, text, image, list of changes and tested
  build in the catalog. `version` and `tag` are only a hint that there is
  something to get.
