# Signed manifests are verified offline, with the Go standard library, against fixed trusted materials

- Status: accepted
- Date: 2026-12-04

A distribution manifest is verified before it is parsed. The signature covers the manifest bytes exactly as shipped, and the verifier holds the trusted materials itself: Ed25519 public keys pinned in the product, keyed by identifier, never fetched, never read from the media under verification and never taken from the manifest being checked. A signature from a key the fixed materials do not pin is refused, and a signature that does not cover these bytes is refused, before any field of the document is trusted. Only then are the recorded digests compared with the delivered payload, because a digest checked before the signature proves nothing about origin.

Verification runs with no network, no external binary and no third-party dependency beyond the Go standard library. It therefore proves that the holder of a pinned key signed these bytes, and that the payload reproduces the digests that document records. It proves nothing about provenance beyond that key, nothing about freshness, and nothing about transparency-log inclusion; a replayed older manifest is refused only by the media revision and digest checks, not by the signature. Scans, inventories and checksums carried with a bundle are integrity aids and never legal clearance or source fulfilment.

Nothing here is executed evidence. This records how a signature is verified; every statement about a delivered bundle stays a plan until a ledger row carries an executed run.

Decided on [Spec ② — distribution manifest, bundle identity and offline verification with recorded refusals](https://github.com/jayyu-asl/OpenDataHub/issues/114), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Ed25519 with pinned public keys and the Go standard library.** Chosen: the verification is a pure function of bytes the platform already holds, so it runs on a host with outbound connectivity denied, it needs no container tooling and no new module, and a customer can read exactly what is checked.
2. **Cosign with a transparency log.** Rejected for R1: it adds an external binary and a network dependency to a path whose whole claim is that it works with the network closed, and the product currently carries neither Cosign nor a container toolchain to run it.
3. **A new third-party signature library.** Rejected: the standard library already verifies Ed25519 and hashes SHA-256, so a dependency would add supply-chain surface to a check whose value is that it is small enough to read.
4. **An X.509 chain to a pinned root.** Rejected: a chain brings validity windows, revocation questions and a policy surface that a bare pinned key does not, and the verification this product needs is "these bytes were signed by the release key", not "this certificate chains to something".
5. **Trust material read from the media or from the manifest.** Rejected: whoever assembles the media would then choose the key that verifies it, and the signature would prove only that the media is self-consistent.

## Consequences

- **Verification is offline and dependency-free.** It runs on a prepared host with outbound connectivity denied, with no container, no binary and no module beyond the standard library.
- **The signature is checked before the document is trusted.** A manifest that parses but is not signed by a pinned key is refused; a digest is never compared against an unverified document.
- **The trusted materials are part of the product.** Adding or rotating a release key is a reviewed change to the product, not a file that arrives with the media.
- **What verification does not prove is stated.** There is no certificate chain, no revocation, no transparency log and no freshness proof beyond the media revision; a customer who needs those must get them from the release process, not from this check.
- **A malformed pin cannot crash the verifier.** A key that is not a usable Ed25519 public key is refused when the trust set is built, so verification never reaches the library call that panics on a wrong-sized key.
