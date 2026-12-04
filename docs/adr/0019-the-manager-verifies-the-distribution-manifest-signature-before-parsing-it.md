# The Manager verifies the distribution manifest's signature before it parses it, against fixed trusted materials

- Status: accepted
- Date: 2026-12-05

At start-up the Manager reads the distribution manifest's sibling signature file, `<distribution_manifest.path>.sig`, a JSON document of exactly two fields: `key_id`, the identifier of the signing key, and `signature`, the base64 Ed25519 signature over the manifest bytes exactly as shipped. The Manager verifies those bytes against the trusted materials the product pins itself and only then parses the document; a parcel that is signed by a key the product does not pin, or whose signature does not cover the bytes, is refused before any field of the manifest is trusted. The refusals carry stable codes: `signature_missing` when the sibling file is absent or unreadable, `untrusted_key` when the fixed materials do not pin the named key, and `signature_invalid` when the file is not the signed document or the signature does not cover these bytes.

The trusted materials are the product's own. `distribution.PinnedTrust()` holds the release key, no configuration key names or widens them, and adding or rotating a release key is a reviewed change to the product under ADR-0008. The Manager refuses to start rather than start with an unverified manifest, so a refused signature is a refused start-up, not a degraded mode.

The checked-in `contracts/distribution/distribution-manifest.json` stays unsigned: the release key's private half is correctly absent from the repository, so a signature checked in beside it would prove nothing. The release process signs the bytes it ships with the release key and places the sibling `.sig` next to the manifest. A Manager configured with the repository's unsigned file therefore refuses to start, and that refusal is the intended behaviour, not a broken fixture.

Tests never weaken the product's trust materials. `app.Options` carries a `Trust distribution.Trust` whose zero value means `distribution.PinnedTrust()`; `cmd/controller` passes nothing, so the shipped binary always verifies against the pinned key. Process-level tests in `internal/app` pass an ephemeral trust and a temporary copy of the checked-in manifest bytes signed by an ephemeral key. The seam-B process tests start a real Manager through a test-only launcher, `tests/seamB/testcontroller`, which reads the ephemeral public key from the file named by `ODH_TEST_DISTRIBUTION_TRUST` and passes it as `app.Options.Trust`. That launcher is test infrastructure under `tests/`; it is never shipped, and the shipped binary has no flag, environment variable or configuration key that reaches the trusted materials.

The verified bytes, the published schema bytes, the signature and the trust are what the delivery service re-verifies at every bundle install, so the manifest the Manager accepted at start-up is the one whose recorded digests are compared with the delivered payload.

Nothing here is executed evidence. This records how the Manager's start-up verification is arranged and which materials it trusts; every statement about a delivered bundle stays a plan until a ledger row carries an executed run.

Decided on [Spec ② — the Manager verifies the distribution manifest's signature before it parses it](https://github.com/jayyu-asl/OpenDataHub/issues/125), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76), and carries forward [ADR-0008](0008-offline-signature-verification-with-fixed-trusted-materials.md).

## Considered options

1. **A sibling `.sig` file, verified before parsing, against pinned keys.** Chosen: the signature travels with the manifest the release process ships, the verifier already exists in `internal/distribution`, and the trust stays fixed in the product so the media cannot choose the key that verifies it.
2. **Configuration naming the signature file or the trusted key.** Rejected: a `signature_path` or `signature_key_id` key lets whoever assembles the media point the Manager at material they control, which is the same failure as reading trust from the media, and requiring signature material the Manager cannot verify is theatre.
3. **Trusted keys supplied by configuration.** Rejected: it widens ADR-0008's fixed materials, so an operator could substitute a key and the signature would prove only that the media is self-consistent.
4. **Signing the checked-in manifest in the repository.** Rejected: it puts the release private key in the repository, and a checked-in signature then proves nothing about origin.
5. **A build-time trust override for tests.** Rejected: it puts a widening channel into the shipped binary; a test-only launcher under `tests/` keeps the product fixed while process-level tests still run a real Manager.
6. **Accepting an unsigned manifest until the release process signs one.** Rejected: that is the gap this decision closes; a shipped Manager must refuse a manifest it cannot verify.

## Consequences

- **Verification precedes parsing.** A signature that is absent, untrusted or over other bytes refuses start-up with a stable code, and no field of the manifest is read before that refusal.
- **The trusted materials stay part of the product.** No configuration key widens them; a release-key change is a reviewed code change.
- **The checked-in manifest is refused.** It is unsigned by design, so the repository's own file cannot start a product Manager; the release process ships the signature.
- **Tests inject trust only in Go or through test-only infrastructure.** `app.Options.Trust` and `tests/seamB/testcontroller` never reach the shipped binary.
- **Delivery re-verifies the accepted manifest.** The signed bytes, schema, signature and trust recorded at start-up are the ones each bundle install verifies.
