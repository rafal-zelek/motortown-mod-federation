# Release trust

Pass a local keyring with the `--keyring PATH` option on an `mtpm` command or set
`MOTORTOWN_TRUST_KEYRING`. Use the same keyring for `mtmod release verify`
and `mtmod release diff`. Install the initial keyring from a trusted source
and confirm the publisher key fingerprint independently of the release. The
first policy revision is normally `1`. Every key is scoped to one GitHub
repository by its HTTPS URL.

The keyring is a JSON object with a revision and a list of key records.

```json
{
  "revision": 1,
  "keys": [
    {
      "id": "<lowercase SHA-256 of the raw Ed25519 public key>",
      "repository": "https://github.com/owner/repository",
      "publicKey": "<standard base64 of the raw 32-byte Ed25519 public key>",
      "status": "active",
      "introducedRevision": 1
    }
  ]
}
```

A key can include UTC RFC 3339 `notBefore` and `notAfter` timestamps.
Verification checks the current time. To derive the ID and public value from
a confirmed Ed25519 SubjectPublicKeyInfo PEM, run:

```sh
openssl pkey -pubin -in publisher-public.pem -outform DER | tail -c 32 | openssl dgst -sha256 -r
openssl pkey -pubin -in publisher-public.pem -outform DER | tail -c 32 | openssl base64 -A
```

## Format and verification

`release-manifest.json` contains RFC 8785 canonical JSON and is signed
byte for byte. `release-manifest.sig` holds the raw 64-byte Ed25519
signature. The manifest binds the repository URL, tag, artifact names,
exact package versions, archive sizes and hashes, and the paths, sizes
and hashes of the embedded package manifests and referenced schemas.

The GitHub connector checks the repository and release tag, verifies the
signature against the publisher key and checks the signed archive size and
SHA-256 before opening the ZIP. A locked install uses its exact tag and
checks the recorded root and package digests. Downloaded archives live
in per-operation temporary files.

Later product releases may carry an unchanged package. An exact version
found in several releases resolves when their package ID, path, archive
SHA-256 and package manifest SHA-256 all match. Resolution picks a stable
product release before a prerelease, by the signed release version, then
the oldest one, then orders by version text and tag. Every release in the
search must have a valid signature by a key in the keyring, and differing
contents stop resolution. Releases signed by a revoked or expired key are never
installed; [Rotation and revocation](#rotation-and-revocation) describes how the
search treats them. A release tagged `federation-v<version>`, `v<version>` or
`<version>` after the requested package version is used directly, without
the search, unless its key is revoked or expired.

Use a `federation-v<version>` tag for a signed release published alongside
ordinary GitHub releases. Releases in the `federation-` namespace require
both trust files; one with only some of them stops the search, and one with
no Federation files at all is ignored. Ordinary tags participate in package
resolution when they publish a detached release signature.

Supply a signing key through `--key-file` on `mtmod` signing commands or
`MTMOD_SIGNING_KEY_FILE`. The external file accepts exactly 32 raw Ed25519
seed bytes or a single unencrypted PKCS#8 Ed25519 PEM private key. Store
the private key outside the project, in a protected file or a CI secret.

For private GitHub repositories, set `MOTORTOWN_GITHUB_TOKEN` or store
the token as the default GitHub credential in the platform credential
store. The token authorizes read requests on the GitHub API. Redirects
to asset storage use GitHub's short-lived asset URLs.

## Rotation and revocation

Pin a separate offline policy authority public key alongside the initial
keyring. Its private key signs the exact bytes of each policy update.
Operators verify the detached signature against the pinned authority before
updating the installed policy.

```sh
openssl pkeyutl -sign -rawin -inkey authority-private.pem -in next.json -out next.sig
mtpm trust rotate --current trusted.json --candidate next.json \
  --signature next.sig --authority authority-public.pem
```

The transition requires a strictly greater revision and preserves all
previous key records and their introduction revisions. A revoked key
cannot become active again. The authority may sign a policy that revokes
all publisher keys.

To rotate a publisher key:

1. Increase the policy revision and add the new key as `active`, with
   `introducedRevision` set to that revision. Leave the old key `active`.
   Distribute this keyring through the same independent channel used for the
   initial policy.
2. Give `mtmod` the new private key. A repository can have several active keys.
   `mtmod` signs with the key it is given and requires that key to be active for
   the repository in the trusted keyring.
3. Publish a release signed with the new key while the old key is still active.
   An unchanged package keeps its version and bytes with
   `--previous-release auto`, and stays installable after the next step. A
   package version that no release carries under the new key does not.
4. Increase the revision again, mark the old key `revoked` and distribute the
   keyring.

If the old key is compromised, revoke it immediately and publish afterwards. No
earlier package can then be reused, so raise `[mod].version`.

`mtmod` writes the current `policyRevision` into each signed root. Verification accepts policy revisions from that key's
introduction through the current keyring revision. Projects record the
trusted policy revision in their lock and reject older local policies. Each target also keeps the highest revision used on it in
`.mtpm/state.json`. It survives `uninstall` and `prune`, and `add`, `install`,
`update` and `remove` refuse an older keyring there, also when the install that
used the newer one failed. `install --locked` does not write the lock; it
verifies the releases again when the revision changes.

Historical releases can still verify while their signing key is active and
within its validity window. To revoke a key, increase the policy revision
and mark its status `revoked`. Revocation applies to all releases signed by
that key, including locked releases and roots signed before the change. The same
package bytes can still be installed from another release signed by a currently
valid key.
Distribution and protection of the keyring are operator responsibilities.

When `mtmod` checks a new release against the published history, a release with a
valid signature by a revoked or expired key still counts in two ways. A new
package version cannot be older than the stable versions it contains, and
`publish` rejects different bytes under a version it already published. It is
never the compatibility baseline: that is the newest release signed by a
currently valid key, and without one no contract comparison takes place. Keep
retired keys in the keyring. A history release signed by a key missing from it,
or with an invalid signature, stops publication.

### Installing after a revocation

`mtpm` installs a package only from a release whose signature is currently valid.
A release with a valid signature by a revoked or expired key in the keyring only
restricts the choice:

- An exact version ignores the release if it does not carry that version, or
  carries it with the same package ID, path, archive SHA-256 and package manifest
  SHA-256 as the validly signed release. Different contents stop resolution. If
  only such releases carry the version, it must be re-published under a current
  key.
- `latest` and `latest-compatible` skip the release if it has a versioned tag, and
  each matching package in it is either older than the selected package or also
  signed with identical contents by a current key. The product release with the
  selected or identical package must be newer than the skipped one. Otherwise
  discovery stops, because the release may hide a newer package.

`add` and `update --check` report the skipped releases. Without a package path, a
revoked release that has the requested version and several packages makes an exact
version ambiguous; specify the path.

When the release recorded in the lock is signed by a revoked or expired key:

- `mtpm install` looks for a validly signed release with the package version,
  path, size, archive hash and manifest hash from the lock. It prints a warning
  and changes the package's `release`, `url`, `release_manifest_sha256` and
  `signature_key` in the lock, and `asset` if the file is named differently.
  Package hashes stay the same. The lock also records the current trust policy
  revision, and findings signed into the new release are reviewed as usual.
- `mtpm install --locked` fails and leaves the lock unchanged. Run `mtpm install`
  without `--locked` to move it.
- A dependency on a commit is not moved. Rebuild that commit under a current key.

An unknown key, an invalid signature or a malformed release stops the search.

Someone who holds a revoked key and can publish to the repository cannot get a
package installed, but can block resolution. A release with a higher package
version, or a newer product release, stops `latest` and `latest-compatible`. A
release with different contents under an existing package version also stops that
exact version, unless the first release found by a package version tag, in the
order listed above, is validly signed. A lock that points to a validly signed release keeps working. Delete the hostile release to
recover. Repository write access alone also allows deleting releases or marking
them as prereleases, which hides them from `latest`.
