# Trust

There are no keys to make, copy or renew. GitHub signs a statement about every
release, an attestation, and `mtpm` checks it before it installs anything.

- [What you see](#what-you-see)
- [What is checked](#what-is-checked)
- [What it does not prove](#what-it-does-not-prove)
- [When GitHub's signing keys change](#when-githubs-signing-keys-change)
- [How `mtpm` searches releases](#how-mtpm-searches-releases)

## What you see

The first time a release is installed, `mtpm` prints one line:

```text
Attested by GitHub: built by github.com/you/hello-mod, released through Mod Federation v0.0.1-rc.7
```

If anything does not match, `mtpm` installs nothing and says what is wrong.
[Error messages](troubleshooting.md#installing)

## What is checked

The attestation is the file `release-manifest.sigstore.json` in the release. `mtpm`
accepts it only if all of this is true:

- [Sigstore](https://www.sigstore.dev), which GitHub uses for public repositories,
  issued its certificate, and it is in Sigstore's public log.
- GitHub Actions made it, on a machine of GitHub.
- The [release workflow](github-actions.md) of Federation made it, called by a release
  tag of Federation.
- It was made for the repository in your command or settings file.
- It covers `release-manifest.json` and every package file.

`release-manifest.json` lists the size and SHA-256 hash of all other files, such as
the VirusTotal result. `mtpm` compares each file it uses with that list before it
opens the ZIP.

The [lock file](mtpm.md#lock-file-and---locked) then records the repository with its
GitHub ID, the workflow and all hashes. `mtpm install --locked` checks the attestation
again and refuses if any of the recorded values differ. If someone takes over the name
of a deleted repository, the ID gives them away.

## What it does not prove

- **It does not say that a mod is safe.** It says which repository the files came
  from.
- Whoever can publish from the author's repository can publish a bad version. Check
  the address when you add a mod: `mtpm` cannot know which author you meant.
- A bad version stays attested after the author deletes it. Installed mods stay too.

## When GitHub's signing keys change

You do nothing. `add`, `update` and `install` download the current list of Sigstore's
keys, the trusted root, from `tuf-repo-cdn.sigstore.dev`. They keep it in
`.mtpm/sigstore/`. If that host cannot be reached, they use the last known list. They
stop only if a release needs a newer one.

`install --locked` never downloads the list. It uses the one in `.mtpm/sigstore/` or
the one inside `mtpm`, whichever is newer.

For a server that only ever runs `--locked`, or has no access to that host, copy the
file from a computer that has it:

```sh
mtpm install --locked --trusted-root trusted_root.json
```

The file is `.mtpm/sigstore/trusted_root.json` in the server folder where you ran
`mtpm add` or `mtpm install`. `--trusted-root` replaces every other list, so take the
file only from a computer you trust.

## How `mtpm` searches releases

You need this only to find out why a version was or was not chosen.

**An exact version.** `mtpm` tries the tags `federation-v1.2.3`, `v1.2.3` and
`1.2.3`. If none carries the mod, it goes through all releases.

- The same version may be in several releases if the files are identical. `mtpm`
  prefers a final release, then the oldest.
- The same version with different files is an error.

**`latest` and `latest-compatible`.** Only final releases count.

**Releases that cannot be checked.** A release with a `mtmod-federation.zip` that has
no valid attestation stops the search, and also stops `mtmod` from publishing the next
version. The author must delete that file from the release. A GitHub release without
the file is ignored.

The tag prefix `federation-` is for repositories that also have ordinary releases
under the same version numbers.
