# Security model

What the signing and installing protect you from, and what they do not. For setup,
see [Keys and trust](trust.md).

- [In short](#in-short)
- [Signatures](#signatures)
- [Virus scan results](#virus-scan-results)
- [Uploads to VirusTotal](#uploads-to-virustotal)
- [Passwords and tokens](#passwords-and-tokens)
- [Threats and tests](#threats-and-tests)
- [How it is tested](#how-it-is-tested)

## In short

- A mod is installed only if its author's key signed it and no file changed since.
- **A signature does not make a mod safe.** Mods run with the full rights of the
  game server. The Lua host keeps mods apart from each other; it is not a sandbox.
- `mtpm` never replaces a file that you or someone else edited.
- You choose which keys to trust. GitHub only stores the files.

## Signatures

The author's Ed25519 key signs the list of release files, with the size and SHA-256
hash of each. A key is valid for one repository. `mtpm` checks the signature, the
files and the ZIP contents before it changes anything on the server.

The lock file records the source, tag, version, hashes, signing key and settings of
every mod. Downloads are temporary: `mtpm` keeps no old versions, so going back
needs the old release to be online.

## Virus scan results

`mtpm` installs a mod without a question only if there is a scan result and no
engine flags the mod. You can accept anything else, but you have to say so.

- **The author publishes the result.** `mtmod` fetches it from VirusTotal and signs
  it with the release. It is still the author's statement: a dishonest author could
  sign a false one. The link leads to VirusTotal itself, so open it and compare.
- **With your own VirusTotal key, `mtpm` asks VirusTotal directly.** A newer report
  replaces the author's. To require this, set `require_independent`.
- The author can add a comment to a finding, but cannot change the scanner's result.
- **What you accept is written to `motortown.toml`** and covers only that exact
  package: its SHA-256 and, for a flagged mod, exactly those findings. A new
  version, or a new finding, stops again.
- "No scan" needs your consent too. Nobody has looked, which is worse than a clean
  result. An empty or unclear report counts as no scan.
- A lock file from an older `mtpm` counts as your consent to the unscanned packages
  in it, and to nothing else.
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
| T1: replaced asset under a tag | E2E mutable ZIP rejection; `internal/github` signed-release tests; `internal/release` verification rejects altered asset | Compromised trusted signing authority can sign different content |
| T2: ZIP traversal or symlink | `internal/archive` unsafe-path tests; `internal/install` archive-safety and target-symlink tests | No hostile local administrator/filesystem race isolation |
| T3: ownership collision | `internal/install` conflict, shared-settings and directory/shared-metadata upgrade tests; E2E config ownership | Atomic replacement applies to binary directory roots; shared edits use the transaction journal |
| T4: fake publisher report | Signed report digest checked before use, link to VirusTotal in every result, optional independent lookup; `internal/commands` scan tests; E2E independent-required policy | Publisher snapshots are not independent scanner verification |
| T5: stale accepted finding | Full fingerprint tests in `internal/security`; `internal/commands` tests that a decision covers one exact package; E2E explicit consent | Operator may deliberately accept the exact finding or a package without a scan |
| T6: new detector after installation | `internal/commands` test that an older report cannot hide a newer finding; install-time lookup | No background monitoring of an already installed package |
| T7: signing-key compromise | `internal/signing` repository binding, policy revision, revocation and signed rotation tests | Trusted policy distribution and administrator protection remain external |
| T8: project/lock credential leak | `internal/credentials` redaction/stdin tests; `internal/commands` external-secret target-only tests; E2E injected credentials | Environment access and target runtime-secret access depend on host permissions |
| T9: config schema confusion | E2E signed schema digest and typed rendering; `internal/config` type/migration and external-reference rejection tests | Schema describes data shape, not application correctness |
| T10: untested game version | `internal/compatibility` tests for tested/supported/untested/known-incompatible/unknown, strict mode and latest-compatible selection | Compatibility evidence cannot establish untested runtime behavior |
| T11: path case collision | `internal/archive` and `internal/install` safety tests reject duplicate/case-fold collisions | Target filesystem implementation remains a host dependency |
| T12: unavailable GitHub/VT | `internal/vt` missing-key, 401, 429, 404, malformed and identity-mismatch fixtures; E2E required-independent failure; lifecycle failure rollback tests | No availability guarantee and no binary cache for offline recovery |
| T13: private binary upload | Explicit creator policy; `internal/vt` policy tests, streamed large-upload fixture, provider-origin validation and credential-redirect tests | Upload disclosure is irreversible; account/provider terms and retention are external |

## How it is tested

`tests/e2e/acceptance_test.go` builds the real `mtmod` and signs two releases of a
[fixture](../tests/e2e/testdata/inert-mod/creator-release.toml) with throwaway keys. It
then installs, updates and removes them through a local server that acts as GitHub.
`tests/e2e/hello_mod_test.go` does the same first install with the
[example mod](../examples/hello-mod/README.md).

The tests do not use the real GitHub, VirusTotal, a system password store or the
game.
