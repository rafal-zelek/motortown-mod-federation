# Security model

What the checks before an install protect you from, and what they do not. For setup,
see [Trust](trust.md).

- [In short](#in-short)
- [Attestations](#attestations)
- [Virus scan results](#virus-scan-results)
- [Uploads to VirusTotal](#uploads-to-virustotal)
- [Passwords and tokens](#passwords-and-tokens)
- [Threats and tests](#threats-and-tests)
- [How it is tested](#how-it-is-tested)

## In short

- A mod is installed only if GitHub attests that it was released from the author's
  repository, and no file changed since.
- **An attestation does not make a mod safe.** Mods run with the full rights of the
  game server. The Lua host keeps mods apart from each other; it is not a sandbox.
- `mtpm` never replaces a file that you or someone else edited.
- You choose the repository. `mtpm` makes sure that the files come from it.

## Attestations

The release workflow of Federation packs the mod and asks GitHub to attest the list of
release files, with the size and SHA-256 hash of each. `mtpm` checks the attestation,
the files and the ZIP contents before it changes anything on the server.
[What exactly is checked](trust.md#what-is-checked)

You trust three parties for this: GitHub, which runs the workflow and names the
repository; Sigstore, which issues the certificates and keeps the public log; and
Federation, whose workflow packs the files. The author's GitHub account decides what is
in the mod.

The lock file records the source, tag, version, hashes, repository ID, workflow and
settings of every mod. `install --locked` compares all of them, so not even a false
trusted root in `.mtpm/sigstore/` can make it install other files. Downloads are
temporary: `mtpm` keeps no old versions, so going back needs the old release to be
online.

## Virus scan results

`mtpm` installs a mod without a question only if there is a scan result and no
engine flags the mod. You can accept anything else, but you have to say so.

- **The author publishes the result.** `mtmod` fetches it from VirusTotal and puts
  it into the release. It is still the author's statement: a dishonest author could
  publish a false one. The link leads to VirusTotal itself, so open it and compare.
- **With your own VirusTotal key, `mtpm` asks VirusTotal directly.** A newer report
  replaces the author's. To require this, set `require_independent`.
- The author can add a comment to a finding, but cannot change the scanner's result.
- **What you accept is written to `motortown.toml`** and covers only that exact
  package: its SHA-256 and, for a flagged mod, exactly those findings. A new
  version, or a new finding, stops again.
- "No scan" needs your consent too. Nobody has looked, which is worse than a clean
  result. An empty or unclear report counts as no scan.
- A clean result is not proof. Scanners know little about Lua mods, and a report
  describes one moment. `mtpm` does not watch installed mods.
- Only whole ZIP files are looked up, not the files inside.

## Uploads to VirusTotal

`mtmod bundle` can upload a mod, and the release workflow does so for test and final
releases if the author gives it a VirusTotal key. [mtmod](mtmod.md#virustotal) lists when it does and
how to turn it off. An accepted upload is not a finished or clean scan. The largest
upload is 650 MiB.

## Passwords and tokens

- `mtpm` and `mtmod` first look at environment variables, then at the system's
  password store: Keychain, Windows Credential Manager or Linux Secret Service.
  They never save a key as plain text.
- The GitHub token and the VirusTotal key are sent only to their own service, and
  not to the servers that downloads are redirected to.
- Values from `[secrets]` go only into the server file you name, not into the
  settings file or the lock file.

## Threats and tests

The middle column names what the tests cover, the last one what stays outside.

| Threat | Implemented evidence | Remaining boundary |
|---|---|---|
| T1: replaced asset under a tag | E2E mutable ZIP rejection; `internal/github` attested-release tests; `internal/release` verification rejects altered asset | Whoever controls the author's repository can release different content; a lock keeps the old one |
| T2: ZIP traversal or symlink | `internal/archive` unsafe-path tests; `internal/install` archive-safety and target-symlink tests | No hostile local administrator/filesystem race isolation |
| T3: ownership collision | `internal/install` conflict, shared-settings and directory/shared-metadata upgrade tests; E2E config ownership | Atomic replacement applies to binary directory roots; shared edits use the transaction journal |
| T4: fake publisher report | Attested report digest checked before use, link to VirusTotal in every result, optional independent lookup; `internal/commands` scan tests; E2E independent-required policy | Publisher snapshots are not independent scanner verification |
| T5: stale accepted finding | Full fingerprint tests in `internal/security`; `internal/commands` tests that a decision covers one exact package; E2E explicit consent | Operator may deliberately accept the exact finding or a package without a scan |
| T6: new detector after installation | `internal/commands` test that an older report cannot hide a newer finding; install-time lookup | No background monitoring of an already installed package |
| T7: attestation from elsewhere or for other files | `internal/attest` tests of repository, workflow, runner, log and digests, also with a real release; root refresh, rotation and rollback tests; `internal/commands` tests that `--locked` stays offline and refuses another repository ID | GitHub, Sigstore and the Federation repository are trusted; a stolen GitHub account of the author can publish |
| T8: project/lock credential leak | `internal/credentials` redaction/stdin tests; `internal/commands` external-secret target-only tests; E2E injected credentials | Environment access and target runtime-secret access depend on host permissions |
| T9: config schema confusion | E2E attested schema digest and typed rendering; `internal/config` type/migration and external-reference rejection tests | Schema describes data shape, not application correctness |
| T10: untested game version | `internal/compatibility` tests for tested/supported/untested/known-incompatible/unknown, strict mode and latest-compatible selection | Compatibility evidence cannot establish untested runtime behavior |
| T11: path case collision | `internal/archive` and `internal/install` safety tests reject duplicate/case-fold collisions | Target filesystem implementation remains a host dependency |
| T12: unavailable GitHub/VT | `internal/vt` missing-key, 401, 429, 404, malformed and identity-mismatch fixtures; E2E required-independent failure; lifecycle failure rollback tests | No availability guarantee and no binary cache for offline recovery |
| T13: private binary upload | Explicit creator policy; `internal/vt` policy tests, streamed large-upload fixture, provider-origin validation and credential-redirect tests | Upload disclosure is irreversible; account/provider terms and retention are external |

## How it is tested

`tests/e2e/acceptance_test.go` builds the real `mtmod` and packs two releases of a
[fixture](../tests/e2e/testdata/inert-mod/creator-release.toml), attested by a Sigstore that runs inside the test. It
then installs, updates and removes them through a local server that acts as GitHub.
`tests/e2e/hello_mod_test.go` does the same first install with the
[example mod](../examples/hello-mod/README.md).

The tests do not use the real GitHub, Sigstore, VirusTotal, a system password store or the
game.
