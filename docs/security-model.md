# Security model

What `mtpm` checks before it installs a mod, what that does not prove, and whom you
trust.

- [In short](#in-short)
- [The attestation](#the-attestation)
- [Sigstore keys](#sigstore-keys)
- [Scan results](#scan-results)
- [DEV mods](#dev-mods)
- [Tokens and secrets](#tokens-and-secrets)
- [Tests](#tests)

## In short

- A released mod is installed only if GitHub attests that the Federation release workflow built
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
- A GitHub-hosted runner made it. The workflow signs only files that it checked on such a
  runner.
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
the workflow and all hashes. `install --locked` checks them all again. Every other
command compares the repository's GitHub ID, also for a new version. So someone who
takes over the name of a deleted repository is refused, until you remove the mod and add
it again.

A mod can bring other mods. Each comes from the repository that the signed manifest of the
first one names, and is checked in the same way. `mtpm plan` and the Mods page list them
with their repositories; the page does so before it installs. A mod that is installed
from one repository is never replaced by one from another. A launcher can also
[reserve](client-api.md#reserved-mods) the IDs of its own mods.

A mod can put files into the game folder, but not everywhere. Refused are your settings
and lock file, the installer's `.mtpm`, the files of UE4SS and the Lua host,
`mtmod/control`, `mtmod/data`, and everything of another mod in `mtmod/mods` and
`mtmod/config`. So are names like `NAME~1`, which Windows can open as another file. This
keeps the records honest; it does not limit what the mod does once the game runs.

`mtpm` installs only from public repositories.

## Sigstore keys

`mtpm` checks attestations with a list of Sigstore's keys, the trusted root.

- `add`, `install`, `update`, `plan` and `verify` refresh it from
  `tuf-repo-cdn.sigstore.dev`. Commands that install keep it in `.mtpm/sigstore/`.
  Without access to that host they use the last known list.
- A stored list that claims to be newer than what Sigstore offers is replaced, with a
  warning. If Sigstore offers less than `mtpm` was built with, the command stops. While
  the host cannot be reached, a list that somebody put into `.mtpm/sigstore/` is trusted:
  whoever can write there can also change the installed mods.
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

## DEV mods

[`mtpm add --dev`](mtpm.md#add---dev) installs an author's working copy. It is not a release
with a check left out, but something else: **nobody attests it, and nothing scans it.** It
is whatever is in that folder at the moment of the install or the reload.

- It needs `[runtime] hot_reload = true`. No flag replaces that.
- `add`, `install`, `plan`, `verify`, `doctor` and `mtmod reload` print
  `DEV (unverified, from <folder>)`.
- `--locked` refuses it. The lock holds its name in `dev = […]`, without version, hash or
  attestation.
- `security.require_independent` refuses it, because it has no scan report.
- The [client API](client-api.md) cannot install one, and does not take over a game folder that holds one.
- Releases next to it are checked as always. There is no way to install a release without
  its attestation.

Whoever can write to the working copy decides what runs in the game after the next reload.
Do not use it on a server that others play on.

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
