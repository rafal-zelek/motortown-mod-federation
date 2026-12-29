# Security model and acceptance evidence

The publisher's repository-scoped Ed25519 key signs the canonical release root. GitHub hosts the signed bytes; it is not the trust authority. The root binds package ZIPs, canonical embedded manifests, config schemas and external evidence by SHA-256 and size. The installer verifies the trusted keyring, release bytes, package identity and archive contents before staging target or profile changes. A lock records exact source/tag/version/assets, hashes, signing identity, compatibility contract and configuration/consent decisions. Downloaded ZIPs are temporary; there is no binary cache or historical install tree.

Publisher findings and publisher ACKs are statements. ACK changes disposition metadata only, records an operation timestamp and never changes the scanner category/result/hash. Installer consent binds the full finding fingerprint: provider, artifact SHA-256, detector ID, category, engine/version, result, report ID and timestamp. Changed findings require new consent. V1 supports archive-level VT identity; external nested-file reports are rejected rather than relabeled as archive evidence.

Direct VT lookup is optional unless the operator requires independent verification. Missing credentials, unavailable report, absent file, coherent clean report and report with findings are distinct states. Empty, inconsistent or wholly inconclusive engine results never mean clean. A successful current report replaces stale VT snapshot findings for the same archive; missing independent evidence retains the publisher findings and fails `require_independent`. A current report is a point-in-time statement, not continuous monitoring.

Creator VT upload requires explicit `if-available` or `required` release policy and an available key; `off` avoids credential lookup. Upload acceptance records an analysis ID; it does not assert a completed or clean analysis. Files above the direct-upload threshold use the provider upload URL, with a 650 MiB limit. Provider credentials are sent only to validated destinations; VT redirects are rejected, and GitHub asset redirects strip authorization. A public upload cannot be undone by this tool. `release build` is noninteractive and does not gate on detection counts.

Credentials resolve environment first, then the platform store: Keychain, Windows Credential Manager or Linux Secret Service. Stdin credentials are one-use unless explicitly stored. A missing/unavailable store has no plaintext fallback. Test credentials below are synthetic; acceptance never queries the host keyring. Operator runtime secrets use external references and are rendered only into protected target configuration; they are excluded from desired state, locks and release assets.

## Executable acceptance

`tests/e2e/acceptance_test.go` builds the current checkout's real `mtmod` executable and example preparation helper. It generates two releases using the inert example, current Git commit and ephemeral keys, runs `bundle` and trusted `release verify`, and confirms publisher findings do not block `release build`. An independent loopback server serves those actual release outputs through GitHub REST routes; the normal `github.Client` is injected into `commands.Service`. There is no production endpoint override in the CLI for this test.

The end-to-end test verifies add-by-URL `@latest` from an empty profile, actual installed payload bytes, feature/config rendering, exact lock hashes and key identity, publisher finding display, failed consent preserving desired state and lock, explicit consent on update, rejection of updates over modified target bytes, uninstall preserving those bytes, required-independent failure without a key, a successful fixture VT report and corrupted mutable ZIP rejection before profile/lock mutation. Real CLI bundling also rejects undeclared extra input and a missing source root. Credential-source acceptance uses an injected in-memory store for absent, environment and platform-store cases; it never accesses a real store.

The command path is exercised through the real publisher CLI; operator lifecycle methods share the CLI implementation but use a loopback-injected source so credentials and external repositories remain outside the test. The complete author/operator setup can also be run with `./examples/inert-mod/demo.sh`.

## Threat coverage

| Threat | Implemented evidence | Remaining boundary |
|---|---|---|
| T1: replaced asset under a tag | E2E mutable ZIP rejection; `internal/github` signed-release tests; `internal/release` verification rejects altered asset | Compromised trusted signing authority can sign different content |
| T2: ZIP traversal or symlink | `internal/archive` unsafe-path tests; `internal/install` archive-safety and target-symlink tests | No hostile local administrator/filesystem race isolation |
| T3: ownership collision | `internal/install` conflict, shared-settings and directory/shared-metadata upgrade tests; E2E config ownership | Atomic replacement applies to binary directory roots; shared edits use the transaction journal |
| T4: fake publisher report | Explicit publisher labeling and optional independent lookup; E2E independent-required policy | Publisher snapshots are not independent scanner verification |
| T5: stale accepted finding | Full fingerprint tests in `internal/security`; E2E explicit finding consent and pinned acknowledgement | Operator may deliberately accept the exact finding |
| T6: new detector after installation | `internal/vt` comparison tests distinguish matched/stale/new/missing/unknown; install-time lookup | No background monitoring of an already installed package |
| T7: signing-key compromise | `internal/signing` repository binding, policy revision, revocation and signed rotation tests | Trusted policy distribution and administrator protection remain external |
| T8: project/lock credential leak | `internal/credentials` redaction/stdin tests; `internal/commands` external-secret target-only tests; E2E injected credentials | Environment access and target runtime-secret access depend on host permissions |
| T9: config schema confusion | E2E signed schema digest and typed rendering; `internal/config` type/migration and external-reference rejection tests | Schema describes data shape, not application correctness |
| T10: untested game version | `internal/compatibility` tests for tested/supported/untested/known-incompatible/unknown, strict mode and latest-compatible selection | Compatibility evidence cannot establish untested runtime behavior |
| T11: path case collision | `internal/archive` and `internal/install` safety tests reject duplicate/case-fold collisions | Target filesystem implementation remains a host dependency |
| T12: unavailable GitHub/VT | `internal/vt` missing-key, 401, 429, 404, malformed and identity-mismatch fixtures; E2E required-independent failure; lifecycle failure rollback tests | No availability guarantee and no binary cache for offline recovery |
| T13: private binary upload | Explicit creator policy; `internal/vt` policy tests, streamed large-upload fixture, provider-origin validation and credential-redirect tests | Upload disclosure is irreversible; account/provider terms and retention are external |

`internal/compatibility/TestEvaluateCompatibilityAndStrict` and `TestSelectLatestCompatible` cover tested/supported/untested, known-incompatible and unknown-build decisions; `internal/github/TestLatestCompatibleAndFederationFailure` exercises selection through signed GitHub fixtures. Platform mismatch is tested. Loader mismatch is enforced by the same evaluator; dedicated fixture coverage is recorded separately if added. `internal/install/TestRejectTargetSymlinkAndMultipleBinaryMappings` and `TestInstallSharedSettings` cover pre-existing target symlinks and composite INI/owned-line edits. `internal/release` covers multi-package bundling, undeclared inputs, contract-version validation and ACK/sign verification.

Credential-backed creator upload uses synthetic keys and local HTTP fixtures in `internal/vt`; real provider access and real OS credential-store integration are intentionally not run. Cross-platform backend availability, production publication, actual game processes and deployment behavior are not claimed as tested.

## Verification record

On 2026-12-29, `go test -race ./...` completed successfully for all packages, including the actual-publisher-output end-to-end fixture. Additional acceptance changes were rerun with the same full command before commit. The tests use temporary directories, ephemeral keys and loopback HTTP; they do not call production GitHub or VirusTotal, read host credentials, start Motor Town or alter a production server.
