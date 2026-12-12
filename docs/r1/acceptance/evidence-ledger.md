# Evidence ledger

The release evidence record required by `ODH-ACC-004`. One row is **one requirement × one case × one run**, so a repeated run adds a row and never overwrites one, and a case that never ran is visible as a row rather than an absence.

## Row fields

| Field | Content |
| --- | --- |
| `ledger_id` | Stable identifier, never reused |
| `prd_requirements` | One or more identifiers from `PRD.md`, never a family range alone |
| `source_decision` | The decision ticket that fixes the detail, with its comment link |
| `case` | Case id from [cases.md](cases.md) |
| `scope` | `mandatory`, `optional`, `deferred` or `excluded`, per `ODH-ACC-004` |
| `path_and_configuration` | Component path, configuration and the selected controls |
| `artifact_and_runtime` | Immutable artifact identity, OS, runtime and image reference |
| `topology` | Declared shape: guest count, role placement, addresses as roles not hosts |
| `substrate_tier` | `T0` or `T1`; `T0` rows are self-checks and are never acceptance |
| `fault_class` | `none`, `in-guest`, `hypervisor` or `guest-loss`; a physical class is outside this acceptance |
| `fixture` | Fixture id plus the parameter set actually used |
| `expected_result` | The pass condition copied from the case, made concrete for this run |
| `numeric_gate` | `F-xx` or `P-xx` reference from [numeric-envelopes.md](numeric-envelopes.md), or `none` |
| `actual_result` | `pass`, `fail` or `not-run`, with the measured value where a gate applies |
| `run_identity` | Date, sequence number and driver identity; three trials are three rows |
| `evidence_location` | Artifact-store path plus digest; never a mutable URL |
| `owner_role` | The accountable role from [README.md](README.md) |
| `technical_approval` | The role that approved the result as evidence |
| `state` | `executed`, `pending-owner` or `no-carrier` |
| `gap_note` | Required whenever `state` is not `executed` or `actual_result` is not `pass`: the reason, the blocking owner and the gate it holds |

## Rules

- A row with `state = executed` and `actual_result = pass` is the only thing that counts as evidence.
- A `pending-owner` row names the external owner and the action it waits for; an unexecuted hypervisor fault is `pending-owner`, never `pass`.
- A `no-carrier` row names why the admitted substrate cannot produce the evidence. It is closed only by an amendment, never by time.
- A row for an EL8 path never borrows an EL9 result, and no row infers a cell from another cell.
- Evidence lives outside the repository. The ledger stores its digest and identity, so a rewritten artifact cannot inherit an old result.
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

The rows a run derives, in one machine-readable table. `cmd/acceptance` writes one
row per case × run from the run's attestation and record; `internal/acceptance`
reads this table and the attestations under `attestations/` and refuses an
executed row that has no matching attestation for the same floor and run identity.
A `substrate_tier` of `T0` is refused here, so a self-check still cannot become a
ledger row.

| ledger_id | case | prd_requirements | scope | floor | substrate_tier | fault_class | run_identity | actual_result | state | evidence_location | gap_note |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| plan-HOST-LISTS-el8-pending | HOST-LISTS | ODH-OPS-004, ODH-OPS-006 | mandatory | el8 | T1 | none | not-run | not-run | pending-owner | none | estate: the acceptance environment provider has not released a T1 EL8 guest, so the host-contract plan has not run |
| plan-HOST-LISTS-el9-pending | HOST-LISTS | ODH-OPS-004, ODH-OPS-006 | mandatory | el9 | T1 | none | not-run | not-run | pending-owner | none | estate: the acceptance environment provider has not released a T1 EL9 guest, so the host-contract plan has not run |
| plan-HOST-FACTS-el8-pending | HOST-FACTS | ODH-OPS-004 | mandatory | el8 | T1 | none | not-run | not-run | pending-owner | none | estate: the acceptance environment provider has not released a T1 EL8 guest, so the host-contract plan has not run |
| plan-HOST-FACTS-el9-pending | HOST-FACTS | ODH-OPS-004 | mandatory | el9 | T1 | none | not-run | not-run | pending-owner | none | estate: the acceptance environment provider has not released a T1 EL9 guest, so the host-contract plan has not run |
| plan-HOST-RECLAIM-el8-pending | HOST-RECLAIM | ODH-OPS-004 | mandatory | el8 | T1 | none | not-run | not-run | pending-owner | none | estate: the acceptance environment provider has not released a T1 EL8 guest, so the host-contract plan has not run |
| plan-HOST-RECLAIM-el9-pending | HOST-RECLAIM | ODH-OPS-004 | mandatory | el9 | T1 | none | not-run | not-run | pending-owner | none | estate: the acceptance environment provider has not released a T1 EL9 guest, so the host-contract plan has not run |
