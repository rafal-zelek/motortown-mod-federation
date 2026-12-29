# Keys and trust

Every release is signed with the author's private key. `mtpm` installs a mod only
if the matching public key is in your keyring.

- [The keyring file](#the-keyring-file)
- [Replace a key](#replace-a-key)
- [A key was stolen](#a-key-was-stolen)
- [Update the keyring on servers](#update-the-keyring-on-servers)
- [Installing after a key was revoked](#installing-after-a-key-was-revoked)
- [What the signature covers](#what-the-signature-covers)
- [How `mtpm` searches releases](#how-mtpm-searches-releases)

## The keyring file

`keyring.json` holds public keys only, so it can be public. The author keeps it in
the mod's repository. Server owners download it and pass it with `--keyring PATH`
or `MOTORTOWN_TRUST_KEYRING`.

```json
{
  "revision": 1,
  "keys": [
    {
      "id": "<SHA-256 of the public key, lowercase hex>",
      "repository": "https://github.com/you/hello-mod",
      "publicKey": "<the 32-byte Ed25519 public key, base64>",
      "status": "active",
      "introducedRevision": 1
    }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `revision` | version of this file; goes up with every change, never down |
| `repository` | the only repository this key is valid for |
| `status` | `active` or `revoked` |
| `introducedRevision` | the `revision` in which the key was added; never changes |
| `notBefore`, `notAfter` | optional time limits, such as `2027-01-01T00:00:00Z` |

[Write a mod](authors.md#set-up-publishing-once) has the commands that create a key
and this file.

The first download is the moment to be careful. Someone who controls the
repository controls the file. If that matters to you, ask the author for the key's
`id` some other way and compare.

`mtpm` remembers the highest `revision` used on a server, also after `uninstall`,
and refuses an older keyring.

## Replace a key

For authors. Do this in order, and existing installations keep working.

1. Add the new key to `keyring.json` as `active`. Raise `revision` by one and use
   that number as the key's `introducedRevision`. Leave the old key `active`.
   Commit it and tell server owners to update their copy.
2. Put the new private key in the `MTMOD_SIGNING_KEY_PEM` secret.
3. Publish a release. An unchanged mod can keep its version.
4. Set the old key to `revoked` and raise `revision` again. Commit it and tell
   server owners again.

Never delete old keys from the file. `mtmod` needs them to check earlier releases,
and a release signed with a missing key stops publishing.

A version that was never released with the new key cannot be installed after step 4.

## A key was stolen

Set the key to `revoked` at once, raise `revision` and tell server owners. Then add
a new key and publish under a higher `version`. Old versions cannot be installed
any more.

Someone with a revoked key and access to the repository cannot get a mod
installed. They can block installs by publishing a fake newer release. Delete that
release to fix it.

## Update the keyring on servers

Replace `keyring.json` with the new file. That is enough for most servers.

If you manage many servers and want updates to be signed too, use a second key that
signs only keyrings. Its public half is copied to the servers once.

```sh
openssl pkeyutl -sign -rawin -inkey authority-private.pem -in next.json -out next.sig
mtpm trust rotate --current keyring.json --candidate next.json \
  --signature next.sig --authority authority-public.pem
```

`mtpm trust rotate` replaces the file only if the signature is good, `revision` is
higher, no key is missing and no revoked key became active again.

## Installing after a key was revoked

- **`mtpm install --locked` fails** and leaves the lock file as it is.
- **`mtpm install` looks for the same files in a release signed with a valid key.**
  If it finds one, it prints a warning, installs from there and updates the lock
  file. If not, ask the author to publish again.
- A mod pinned to a commit does not move. The author must build that commit again.

An expired key, past `notAfter`, is treated the same way.

## What the signature covers

`release-manifest.json` lists the repository, the tag, the commit, and the size and
SHA-256 hash of every file. That list is signed with Ed25519, byte for byte, into
`release-manifest.sig`. Its JSON follows RFC 8785.

`mtpm` checks the signature first, then the downloaded files against the list, and
only then opens the ZIP. With `--locked` it also compares with the hashes in the
lock file.

A VirusTotal result that the author publishes is one of the signed files. The
signature proves that the author published it, not that the mod is safe.

## How `mtpm` searches releases

You need this only to find out why a version was or was not chosen.

**An exact version.** `mtpm` tries the tags `federation-v1.2.3`, `v1.2.3` and
`1.2.3`. If none carries the mod, it goes through all releases.

- The same version may be in several releases if the files are identical. `mtpm`
  prefers a final release, then the oldest.
- The same version with different files is an error.

**`latest` and `latest-compatible`.** Only final releases count.

**Releases that cannot be checked.** A release signed with an unknown key, or with a
bad signature, stops the search. A GitHub release without Federation files is
ignored.

**Releases signed with a revoked or expired key** are never installed. For an exact
version, one that carries the same version with other files stops the search. For
`latest`, one that could hide a newer mod does. `add` and `update --check` print the
releases they skipped.

**When `mtmod` publishes**, old releases with revoked keys still count: a new
version cannot be lower than a published final one, and a published version cannot
get different files.

The tag prefix `federation-` is for repositories that also have ordinary releases
under the same version numbers.
