# MotorTown Mod Federation

Install and publish signed Motor Town dedicated-server mod packages.

- **mtpm** verifies signed GitHub Releases and installs exact package versions into a server directory. The desired profile holds dependency versions, typed settings and finding consent. The lock pins the release, archive, package manifest and resolved configuration.
- **mtmod** validates and packages finished mod artifacts, creates and signs release manifests, and verifies a release before publication.

An install uses temporary downloads. Updates replace package-owned paths and removals preserve target files changed by the operator. Rollback re-downloads the exact versions in an earlier lock.

Build both commands with the Go version in `go.mod`.

```sh
go install ./cmd/mtpm ./cmd/mtmod
```

See [Getting started](docs/getting-started.md), [Release trust](docs/trust.md) and the [runnable inert package example](examples/inert-mod/README.md).

[MIT license](LICENSE).
