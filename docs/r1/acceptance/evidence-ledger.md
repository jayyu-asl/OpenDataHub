# Evidence ledger

The release evidence record required by `ODH-ACC-004`. One row is **one requirement × one case × one run**, so a repeated run adds a row and never overwrites one, and a case that never ran is visible as a row rather than an absence.

## Row fields

| Field | Content |
| --- | --- |
| `ledger_id` | Stable identifier, never reused; it names the plan, the case, the requirement, the floor and the run |
| `prd_requirements` | Exactly one identifier from `PRD.md` per row, never a family range alone; a case with several requirements contributes a row for each |
| `source_decision` | The decision ticket that fixes the detail, with its comment link |
| `case` | Case id from [cases.md](cases.md) |
| `scope` | `mandatory`, `optional`, `deferred` or `excluded`, per `ODH-ACC-004` |
| `floor` | The admitted operating-system major the row proved: `el8` or `el9`. It is read from the run's attestation, and a row for an EL8 path never carries an EL9 result under it |
| `path_and_configuration` | Component path, configuration and the selected controls |
| `artifact_and_runtime` | The build the run exercised together with the floor and kernel it ran on, written once into the attestation and copied from it; the ledger never infers it from another cell |
| `topology` | Declared shape: guest count, role placement, addresses as roles not hosts |
| `substrate_tier` | `T0` or `T1`, derived from the host target the run addressed rather than declared by the caller; `T0` rows are self-checks and are never acceptance |
| `fault_class` | `none`, `in-guest`, `hypervisor` or `guest-loss`; a physical class is outside this acceptance |
| `fixture` | Fixture id plus the parameter set actually used |
| `expected_result` | The pass condition copied from the case, made concrete for this run |
| `numeric_gate` | `F-xx` or `P-xx` reference from [numeric-envelopes.md](numeric-envelopes.md), or `none` |
| `actual_result` | `pass`, `fail` or `not-run`, with the measured value where a gate applies |
| `run_identity` | Date, sequence number and driver identity; three trials are three rows |
| `evidence_location` | Artifact-store path plus `#sha256:` digest; never a mutable URL |
| `owner_role` | The accountable role from [README.md](README.md) |
| `technical_approval` | The role that approved the result as evidence |
| `state` | `executed`, `pending-owner` or `no-carrier` |
| `gap_note` | Required whenever `state` is not `executed` or `actual_result` is not `pass`: the reason, the blocking owner and the gate it holds |

This table is the frozen shape. The `## Rows` table below carries the same fields in the same order, and `internal/acceptance` refuses a machine table that names a different set, so the description and the schema cannot drift apart.

## Rules

- A row with `state = executed` and `actual_result = pass` is the only thing that counts as evidence.
- A `pending-owner` row names the external owner and the action it waits for; an unexecuted hypervisor fault is `pending-owner`, never `pass`.
- A `no-carrier` row names why the admitted substrate cannot produce the evidence. It is closed only by an amendment, never by time.
- A row for an EL8 path never borrows an EL9 result, and no row infers a cell from another cell.
- Evidence lives outside the repository. The ledger stores its digest and identity, so a rewritten artifact cannot inherit an old result; the gate recomputes the digest whenever the artifact is a readable local file and refuses a mismatch, and outside the checkout it can only carry the digest it was given, which is why the artifact store is the place the digest is taken from.
- Public synthetic fixtures, manifests and case definitions are safe to publish. Customer identities, entitlement and legal evidence never enter this ledger; the licensing gate keeps its own protected record.

## Pre-execution seed

[ledger-seed.md](ledger-seed.md) holds the seeded rows. Before any run, each case contributes rows with `state = pending-owner`, `actual_result = not-run`, the requirement identifiers already mapped and the blocker named. That seed is the planning half of the handoff: it makes the remaining gaps countable instead of invisible.

## Gates

| Gate | What it requires |
| --- | --- |
| Planning completion | Every case has seeded rows; every requirement in scope has at least one case; every number is F, P with a producer, or N |
| Implementation and test handoff | Interfaces, rules, fixtures, schema and methods are frozen; no row depends on a machine to be understood |
| R1 internal acceptance | Every R1 row is `executed` and `pass`, or disposed as `pending-owner` or `no-carrier` with an approved scope note |
| 1.0 publication | Every row re-run on the 1.0 artifacts, on both OS floors, delivery and licensing rows approved separately |

A gate is not passed by elapsed time, by a green health endpoint, or by an approval that names no row.

## Rows

One row is one requirement × one case × one run, so a case with several requirements contributes a row for each and a repeated run adds a row rather than overwriting one. A run of an acceptance plan derives the rows from its attestation and record; the plan `cmd/acceptance` runs today is the host contract, which is the substrate's own contract, so it writes an attestation and a record and derives none. `internal/acceptance` reads this table, the [seed](ledger-seed.md) and the attestations under `attestations/`, and refuses a row whose case and floor the seed does not carry, an executed row that has no matching attestation for the same floor and run identity, and an evidence digest that does not match a readable artifact. A `substrate_tier` of `T0` is refused here, so a self-check still cannot become a ledger row.

No run has executed, so this table has no row: the planning half of the handoff is [ledger-seed.md](ledger-seed.md).

| ledger_id | prd_requirements | source_decision | case | scope | floor | path_and_configuration | artifact_and_runtime | topology | substrate_tier | fault_class | fixture | expected_result | numeric_gate | actual_result | run_identity | evidence_location | owner_role | technical_approval | state | gap_note |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
