# The Agent pins the role documents it admits in its own build, and refuses to start on anything else

- Status: accepted
- Date: 2026-12-05
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

A host that runs an Agent reads a role manifest and its published schema that principal A placed there, and the Agent builds its admission from that role manifest. ADR-0014 pins the digest of both documents in the distribution manifest and the delivery install verifies the placed copies against it, but the Agent itself checked nothing: whatever bytes sat at the configured path became the admission. The exposure is bounded, because a swapped manifest can only make the Agent attempt commands the host's own privilege list refuses, but admission should not rest on a file the Agent cannot check.

The trust source is a digest compiled into the Agent. `internal/agentconfig` carries `RoleManifestDigest` and `RoleManifestSchemaDigest`, the sha256 digests of `contracts/roles/starter-set.json` and `contracts/roles/role-manifest.schema.json` as the build shipped them. Before the Agent parses either document it reads both from the configured paths, reproduces their digests and compares them with these constants. An unreadable document is refused as `placed_document_unreadable` and a document that reproduces another digest is refused as `placed_document_mismatch`, naming the path, the digest it reproduced and the digest the Agent pins; either refusal stops the Agent at start-up through the existing `StartRefusal`, before any admission exists and before any connection is attempted.

No runtime channel supplies the pin. The Manager does not send one, the delivery install does not write one, and the configuration file cannot declare one, so the value the Agent checks against is the value its binary was built with. A digest that travelled over the route the Agent is connected to, or that arrived beside the document it is meant to check, would be checked by the same party that supplies the document and would establish nothing. ADR-0014's second considered option rejected the Manager-supplied variant for the same reason.

A drift test keeps the pin honest against the files the build ships. A test in `internal/agentconfig` recomputes both digests from the contract files and compares them with the constants, and a second test asserts that the distribution manifest's `placed_documents` entries for `role-manifest` and `role-manifest-schema` carry the same two digests. The pins, the shipped files and the distribution manifest therefore move together: an edit to a role document that leaves a pin or a distribution entry behind fails the build instead of reaching a host.

The Manager-side verification at delivery install is unchanged (ADR-0014). It reads the placed copies over the privileged route and compares them with the signed distribution manifest before any package entry runs, which is what makes the refusal recorded and attributable. The Agent's check is the second reader of the same fact: one source of truth, two moments of checking, and no second pinning authority.

Nothing here is executed evidence. This records which digest the Agent trusts, where it comes from and what refuses what; every statement about behaviour stays a plan until a ledger row carries an executed run.

Decided on [Spec ② — the Agent verifies the role manifest placed on its host](https://github.com/jayyu-asl/OpenDataHub/issues/123), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Pin the digests in the Agent build, with a drift test against the contract files and the distribution manifest.** Chosen: the Agent's admission is built from bytes its own binary can vouch for, and the pin cannot drift from the shipped document without failing the build.
2. **Let the Agent compare the placed digest with the digest the Manager sends when the session starts.** Rejected: the pin would arrive over the channel the Agent is checking against, so the Manager would become a second pinning authority and a compromised route would supply both the document and the value it is checked against.
3. **Require the delivery install's record to be present on the host and trust that.** Rejected: the Agent would then be reading a record of a past observation rather than the bytes on its disk, and a swap after the install would be invisible.
4. **Keep trusting the placed documents, on the reading that the host's own privilege list bounds the damage.** Rejected: the bound is real but it is the host's list, not the Agent's own admission, and an admission derived from a document the Agent cannot check makes the product's claim about what an Agent may do depend on who could write to a path.
5. **Verify only the role manifest.** Rejected: the schema constrains what the Agent accepts as a manifest, so a replaced schema widens the set of documents the pinned manifest could be re-read as and the two documents are pinned together everywhere else.

## Consequences

- **Changing the declared role manifest or its published schema requires rebuilding the Agent.** The digests live in the binary, so the change and the new pin are one reviewed change to `internal/agentconfig` and to the distribution manifest; a host cannot be given a new role document under an older Agent.
- **An Agent refuses a host it does not recognize.** A host whose placed documents are older or newer than the Agent installed on it refuses to start with a named reason rather than admitting an unintended set of commands, so the two artifacts of one release move together.
- **The refusal is a start-up refusal.** It happens before the admission is built, before any connection is attempted and before any privileged command exists, and it names the path and both digests so an operator does not have to compare files by hand.
- **The Manager-side check is untouched.** The delivery install keeps verifying the placed copies against the signed distribution manifest and recording the refusal there; the Agent's check adds a second reader, not a second verifier seam.
- **The pins are asserted in three places, in one build.** The contract file, the Agent's constant and the distribution manifest's `placed_documents` entry are compared by tests, so an unreviewed edit to any one of them fails the build.
