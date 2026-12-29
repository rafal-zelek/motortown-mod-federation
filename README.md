# MotorTown Mod Federation

Install and publish signed Motor Town dedicated-server mod packages.

- **mtpm** verifies signed GitHub Releases and installs exact package versions into a server directory. The desired profile holds dependency versions, typed settings and finding consent. The lock pins the release, archive, package manifest and resolved configuration.
- **mtmod** validates and packages finished mod artifacts, creates and signs release manifests, and verifies a release before publication.

An install uses temporary downloads. Updates replace package-owned paths and removals preserve target files changed by the operator. Rollback re-downloads the exact versions in an earlier lock.

Build both commands with the Go version in `go.mod`.

```sh
go install ./cmd/mtpm ./cmd/mtmod
```

From a mod checkout, initialize the author recipe once. Replace the sample repository and installation target with yours.

```sh
mtmod release init --repository owner/my-mod --package-id owner.my-mod --target Mods/MyMod
mtmod bundle ./dist
```

`dist/` contains the finished build. The recipe controls installation paths, features and dependencies. The CLI writes the package manifests, ZIPs, SPDX inventory, provenance and checksums to `dist/release/`. Supply an external signing key for publication.

See [Getting started](docs/getting-started.md), [Release trust](docs/trust.md) and the [runnable inert package example](examples/inert-mod/README.md).

[MIT license](LICENSE).
