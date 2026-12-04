# A Component Bundle is identified by its content digest, and a published identity never moves

- Status: accepted
- Date: 2026-12-04

A Component Bundle's identity is the SHA-256 digest of its payload, computed over the bundle's entries in ascending path order with each path, its byte length and its content fed into one hash. The digest is the identity: not the file name, not the version string, not the directory it happens to sit in. The distribution manifest records that digest once, and every other document — the role manifest, the privilege lists, the unit files, the handoff packet — names an artifact by id and resolves it through the distribution manifest.

Because the identity is derived from content, publishing is a commitment. A bundle whose payload no longer reproduces the recorded digest is not a newer build of the same artifact; it is different content, and verification refuses it. A distribution that declares one artifact id under two identities is refused as well, because a published identity cannot be republished. The immutable payload directory a bundle is installed into carries the digest prefix next to the artifact id and version, so the path a reviewer reads is bound to the content that was verified.

Nothing here is executed evidence. This records how identity is derived; every statement about a delivered bundle stays a plan until a ledger row carries an executed run.

Decided on [Spec ② — distribution manifest, bundle identity and offline verification with recorded refusals](https://github.com/jayyu-asl/OpenDataHub/issues/114), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Content digest as the identity, pinned once in the distribution manifest.** Chosen: the digest binds the manifest's claim to the concrete bytes on disk, so a validly signed manifest cannot be paired with substituted or corrupted payload, and the identity is stable across file names, paths, timestamps and archive ordering.
2. **Version string as the identity.** Rejected: a version says what a build was called, not what it contains. Two builds can share a version and differ, and a version can be reused after a rebuild, so a version-pinned path can be re-pointed at different content without any check noticing.
3. **A registry-assigned identifier.** Rejected: it makes identity an assignment rather than a property of the payload, so verification can only prove that a name was handed out, never that the content is the content that was published.
4. **Identity pinned in each consumer document.** Rejected: the role manifest, the unit files and the handoff packet would each carry a copy of the same identity, and the first copy that drifts turns a review of one document into a reconciliation of four.

## Consequences

- **The distribution manifest is the only place an identity is pinned.** Every other reference resolves through it, and a reference to an artifact the distribution does not pin is refused rather than defaulted.
- **Verification refuses content that does not reproduce the recorded digest.** A damaged set, a substituted payload and a rebuilt bundle under the same version are all the same refusal, and the refusal names the identity that was expected.
- **A payload directory cannot be silently re-pointed.** The installed path carries the digest prefix, so changing content changes the path and the privilege entry that names it.
- **Publishing is a commitment.** Republishing an artifact id under a second identity is refused; a new identity is a new artifact or a new distribution release.
- **The digest is an integrity aid and nothing more.** It proves that the payload is the payload the manifest names; it says nothing about licences, redistribution rights or source fulfilment, which stay outside this product's claims.
