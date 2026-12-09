# The distribution manifest pins the documents it places on a host, and one verifier records every refusal

- Status: accepted
- Date: 2026-12-04
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

A host that runs an Agent reads a role manifest and its published schema that principal A placed there. Until this decision the distribution manifest pinned artifacts, the media revision, the payload root and the admitted cells, and nothing pinned those two documents, so the Agent trusted whatever the route had written (ADR-0010 recorded that as a consequence). The distribution manifest now carries a required `placed_documents` list: every document the distribution places on a host is pinned there by id and by the sha256 digest of its bytes, and a document the distribution does not pin, a document that carries no content and a document that does not reproduce its pinned digest are refused. The pinned R1 distribution pins the declared role manifest and its published schema; changing either file is a reviewed change to this manifest.

The same verifier checks the runtime a host actually runs. An observed running executable is compared with the payload the distribution pinned for the bundle it belongs to: an executable outside the immutable payload root, an executable the payload does not carry and an executable whose digest is not the one the payload carries are all refused. Identity therefore stays a content digest (ADR-0007), verification stays offline against fixed trusted materials (ADR-0008), and every one of these refusals is recorded in a transaction the verifier commits itself (ADR-0009) through the one recording seam the distribution package already owns. No second verifier and no second audit path is added: media, placed documents and observed runtime are three checks of the same signed manifest.

Package installation is the emitted List A entry and nothing else: the offline repository id comes from the role manifest, every other repository is disabled by the entry itself, and the package names come from the role manifest for the roles the host intends to run. The installed package is never taken as evidence of what runs; the running binary's own digest is.

Nothing here is executed evidence. This records which document is pinned where and which check refuses what; every statement about behaviour stays a plan until a ledger row carries an executed run.

Decided on [Spec ② — signed offline repository install with outbound denied, and distinct activation states](https://github.com/jayyu-asl/OpenDataHub/issues/115), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Pin the placed documents in the distribution manifest and verify them, and the observed runtime, in the distribution verifier.** Chosen: the distribution manifest stays the only place an identity is pinned, the Agent stops trusting what the route wrote, and one package keeps one recording seam.
2. **Let the Agent hash the placed manifest and compare it with a digest the Manager sends at start-up.** Rejected: the digest would travel with the very channel whose result it is meant to check, and the Manager would become a second pinning authority.
3. **Add the two documents as artifacts of kind `definition`.** Rejected: an artifact identity is the digest of a bundle payload, not of one file, and the placement destinations are host paths the role manifest already declares; a second identity scheme for two files would make the manifest harder to read, not easier.
4. **Accept the installed package as the runtime identity.** Rejected: the product's claim is that a path runs what the release pinned, and an installed package says nothing about the process that is actually running.
5. **Record these refusals through a delivery-specific audit action.** Rejected: a second audit path for the same kind of fact splits the evidence a reviewer reads.

## Consequences

- **The Agent no longer trusts the role manifest as principal A placed it.** The install operation reads the placed role manifest and its schema from the host, verifies both against the pinned digests before any package entry runs, and refuses the operation with the recorded refusal when either differs.
- **A change to the declared role manifest or its published schema is a reviewed change to the distribution manifest.** The pinned digests and the shipped files are asserted together, so an unreviewed edit fails the build rather than reaching a host.
- **A distribution manifest that places nothing must still declare the list.** `placed_documents` is required with at least one entry; a distribution that places a document it does not pin is refused as `unknown_document`.
- **The observed runtime is checked against the payload, not against the package.** A unit whose executable lies outside the immutable payload root is refused before the bundle can be called validated, which is what keeps data, configuration and secrets out of the payload closure.
- **One verifier, one recording seam.** Media, placed documents and observed runtime refusals carry the same action, the same object type and the same detail shape as the media refusals of ADR-0009.
