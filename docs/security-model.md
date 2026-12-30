# Security model

What `mtpm` checks before it installs a mod, what that does not prove, and whom you
trust.

- [In short](#in-short)
- [The attestation](#the-attestation)
- [Sigstore keys](#sigstore-keys)
- [Scan results](#scan-results)
- [Tokens and secrets](#tokens-and-secrets)
- [Tests](#tests)

## In short

- A mod is installed only if GitHub attests that the Federation release workflow built
  it from the repository you named, and no file changed since.
- **This does not make a mod safe.** A mod can do anything the game process can. The
  Lua host keeps mods apart from each other; it is not a sandbox.
- Whoever can publish from the author's repository can publish a bad version. Check the
  address: `mtpm` cannot know which author you meant.
- A bad version stays attested after its author deletes it, and stays installed.

You trust GitHub, which runs the workflow and names the repository; Sigstore, which
issues the certificate and keeps the public log; this repository, whose workflow packs
the files; and the author. There are no author keys.

## The attestation

A release holds `release-manifest.sigstore.json`, a signed statement about the release.
`mtpm` accepts it only if all of this is true:

- [Sigstore](https://www.sigstore.dev) issued its certificate, and it is in Sigstore's
  public log.
- A GitHub-hosted runner made it.
- The [release workflow](github-actions.md) of this repository made it, called by a
  release tag.
- It was made for the repository you named.
- It covers `release-manifest.json` and every package.

The manifest lists the size and SHA-256 of the other files. `mtpm` compares them before
it uses them. The first time it installs a release, it says who built it:

```text
Attested by GitHub: built by github.com/rafal-zelek/motortown-companion, released through Mod Federation v0.0.1-rc.7
```

The [lock file](mtpm.md#lock-file-and---locked) records the repository, its GitHub ID,
the workflow and all hashes. `install --locked` checks them all again. So someone who
takes over the name of a deleted repository is refused.

`mtpm` installs only from public repositories.

## Sigstore keys

`mtpm` checks attestations with a list of Sigstore's keys, the trusted root.

- `add`, `install`, `update`, `plan` and `verify` refresh it from
  `tuf-repo-cdn.sigstore.dev`. Commands that install keep it in `.mtpm/sigstore/`.
  Without access to that host they use the last known list.
- `install --locked` never downloads it. It uses the stored list or the one built into
  `mtpm`.
- `--trusted-root FILE` replaces every other list. Take the file only from a computer
  you trust:

  ```sh
  mtpm install --locked --trusted-root trusted_root.json
  ```

  The file is `.mtpm/sigstore/trusted_root.json` of another installation.

## Scan results

`mtpm` installs without a question only if there is a VirusTotal result and no engine
flags the mod. Otherwise [you decide, file by file](mtpm.md#virus-scan-results).

- The result in a release is the **author's statement**: `mtmod` fetched it, but a
  dishonest author could change it. Open the link and compare, or use your own
  VirusTotal key.
- A clean result is not proof. Scanners know little about Lua.
- A report describes one moment. `mtpm` does not watch installed mods.
- Only whole ZIP files are looked up, not the files inside.

`mtmod` and the release workflow can upload a mod to VirusTotal, where others can
download it. [When](mtmod.md#virustotal)

## Tokens and secrets

- `mtpm` and `mtmod` read keys from environment variables, or from the system's password
  store: Keychain, Windows Credential Manager or Linux Secret Service.
- The GitHub token and the VirusTotal key are sent only to their own services.
- Values of [`[secrets]`](mtpm.md#passwords-and-api-keys) go only into the file you
  name, not into the settings or lock file.

## Tests

The [end-to-end tests](../tests/e2e/) build `mtmod`, pack releases, attest them with a
test Sigstore and install them from a local server that acts as GitHub. They do not use
the real GitHub, Sigstore, VirusTotal or the game.
