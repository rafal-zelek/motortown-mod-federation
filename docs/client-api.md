# Client API

The Go package `github.com/rafal-zelek/motortown-mod-federation/client` lets a
launcher install, update, repair and remove mods in the game client. It does not
run `mtpm` and never prints: results, refusals and progress are data.

A complete program is in [`client/example_test.go`](../client/example_test.go),
which every test run compiles. The core of it:

```go
mods, err := client.New(client.Options{Dir: dir})
catalog, err := mods.Catalog(ctx, "https://github.com/author/mods")
plan, err := mods.Plan(ctx, game, catalog.Install(catalog.Mods[0]))
result, err := mods.Apply(ctx, plan, client.Decisions{}, progress)
```

`game` is the folder that contains `MotorTown`.

## Functions

| Function | What it does | Network |
| --- | --- | --- |
| `ParseRepository` | turns a pasted link into `owner/name` | no |
| `Catalog` | downloads and checks the [catalog](catalog.md) | yes |
| `SavedCatalog` | the last good catalog | no |
| `CatalogFile` | one image or changelog that the catalog names | yes, or the saved copy |
| `ReleaseInfo` | downloads a release, verifies it, describes one mod | yes, or the saved copy |
| `Status` | installed mods, file changes, foreign loader, game running | no |
| `Plan` | what a change would do and what blocks it | no |
| `Apply` | makes the change in four steps | yes |
| `Repair` | finishes or undoes an interrupted change | no |
| `Remove` | removes a mod, and UE4SS with the last one | no |

An error in one catalog entry hides only that mod, listed in `Catalog.Hidden`.

## Errors and blockers

Every error is a `*client.Error`, except one from `New`. Decide by `Kind`; its
text is for logs. `Error.Step` says where `Apply` stopped, and `Error.Blockers`
has everything that has to change first. Blockers known without a download are
already in `Plan.Blockers`, which is not an error.

| Player may accept | Never |
| --- | --- |
| `flagged`, `unscanned`, `unknown-build` | all others, such as `attestation-missing`, `attestation-invalid`, `catalog-mismatch`, `release-replaced`, `repository-changed` |

To go on, pass the blocker to `Decisions.Accept` and call `Apply` with the same
plan. A decision holds for one file, or for one mod version on one build of the
game. Accepted scan results are saved in `motortown.toml`. The decision about
the game build is not saved: keep it yourself if you do not want to ask again.

`Apply` does not trust the plan. Under the installation lock, right before the
first write, it checks again that the game is closed and that neither the game
nor the mods changed. It extracts the bytes in memory that it verified, not a file
that it opens again.

## What the launcher has to do

- Keep `Result.RepositoryID` with each repository, and pass it in
  `Change.RepositoryID`. Then another repository that takes over the name is
  refused, also when no mod of it is installed. After a rename,
  `Result.Repository` has the new name.
- After `Repair`, look at `RepairResult.Status`. `Repair` restores the state before
  or after the change. Files that a player or Steam deleted need
  `Plan` and `Apply` with `InstalledMod.Reinstall()`, which downloads the release.
  Files that a player changed are never overwritten (`changed-files`): show them,
  and let the player move them away.
- If a catalog is newer than its release, `Apply` fails with `download-failed` and
  `HTTPStatus` 404. `Mod.Previous` has the releases before it.
- Show `Provenance` as "published from". `Binaries` is always `packaged-only`: the
  attested workflow packs what the author's own job built.

## Files

`Options.Dir` belongs to one game folder. It must be outside of it.

| Path | Content |
| --- | --- |
| `motortown.toml`, `motortown.lock` | chosen mods, accepted scan results, exact versions |
| `sigstore/` | keys that check attestations |
| `cache/` | catalogs up to 16 MB, images up to 128 MB, releases up to 512 MB, and UE4SS; safe to delete |

In the game folder, `.mtpm/` records which files belong to mods, and an
interrupted change. `mtmod/data/<id>/` is never deleted. If `Options.Dir` is lost,
`Status` still finds the mods (`unrecorded`), and they can be removed or installed
again.

## Hosts

- `raw.githubusercontent.com`: catalogs, images, changelogs
- `github.com`, which redirects to `*.githubusercontent.com` or
  `*.blob.core.windows.net`: releases and UE4SS
- `tuf-repo-cdn.sigstore.dev`: keys, at most once a day per `Client`, when a
  release is verified. Without it the last known keys are used.

`api.github.com` is never used. `Options.HTTPClient` sets the transport for all
but the Sigstore host. With `Options.UE4SSArchive` UE4SS is not downloaded; the
file must be exactly `client.UE4SSURL`.

## Limits

- Only attested releases. A game folder with a [DEV mod](security-model.md#dev-mods) stays
  `ManagedBy` its `mtpm` settings. If those are gone, or `Options.Dir` names a DEV mod,
  `Status`, `Apply` and `Remove` fail.
- A `Client` is safe for concurrent use. One change runs at a time, others get
  `busy`. Use one `Client` per `Dir`.
- A release is at most 256 MB and is held in memory.
- `Plan` refuses an older version than the installed one.
- A running game is detected only on Windows.
- A release that was published under an old repository name can be installed only
  if the repository's ID is already known.
