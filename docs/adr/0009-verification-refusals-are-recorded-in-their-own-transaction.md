# A verification refusal is recorded in a transaction the verifier commits itself

- Status: accepted
- Date: 2026-12-04

Verification changes nothing: it reads a manifest, a signature and a delivered media set and answers. A refusal therefore has no effect to be atomic with, and the record of the refusal must not depend on the caller's transaction outcome. The verifier appends the refusal to the management audit chain through `internal/audit` inside a transaction it opens and commits itself, and it returns the refusal to the caller. When the record cannot be written — an unattributable event, a refused detail, a chain that will not settle — the verifier returns that failure instead of the refusal, because a refusal without durable attributable evidence is not a refusal the platform may report.

The recorded event carries the stable refusal code, the English reason, the media revision and the claim the media set made, attributed to the actor the caller names. Audit and evidence stay English, as ADR-0003 requires; the code is what an interface renders.

Nothing here is executed evidence. This records where a refusal is written; every statement about behaviour stays a plan until a ledger row carries an executed run.

Decided on [Spec ② — distribution manifest, bundle identity and offline verification with recorded refusals](https://github.com/jayyu-asl/OpenDataHub/issues/114), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **The verifier opens and commits its own transaction.** Chosen: the record survives whatever the caller decides to do next, which is the whole point of recording a refusal, and it needs no discipline from a caller that is already unwinding.
2. **Append inside the caller's transaction.** Rejected: verification is invoked from paths that are themselves refusing work, and a caller that rolls back on a refusal would erase the record of the refusal; the audit chain would then show an operation that ended without saying why.
3. **An operation observation on the attempt.** Rejected for this ticket: verification is a Manager-side check over bytes, not an Agent-executed effect, and the attempt that would carry the observation belongs to the install path that consumes this package; making verification depend on an attempt would couple an integrity check to execution.
4. **Return the refusal and let the caller record it.** Rejected: "each refusal is recorded" would become a property of every future caller instead of a property of verification, and the first caller that forgets would leave a silent gap.

## Consequences

- **Every refusal this package raises is recorded by this package.** The pure verification functions remain available for a caller that records in its own way, and the recorded wrapper is the one that guarantees the record.
- **A refusal that cannot be recorded fails closed.** The caller receives the recording failure rather than a refusal the audit chain does not carry.
- **The record is attributable and machine-readable.** It carries the stable code, the media revision and the claim, so a refusal can be counted and compared without reading prose.
- **The audit chain stays append-only and hash-linked.** The refusal is appended through the same `internal/audit` path as every other management event, so verification cannot write evidence outside the chain.
