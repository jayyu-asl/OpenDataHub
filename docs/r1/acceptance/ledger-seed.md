# Ledger seed

The rows that exist before any run. One seed row per case and OS floor, carrying the requirement set that case answers; at execution the runner expands each seed row into one ledger row **per requirement × run**, so `CORE-9P` with nine requirements and three trials produces twenty-seven rows. A case that runs on both floors contributes a row per floor, because a row for an EL8 path never borrows an EL9 result.

Every seed row is `state = pending-owner`, `actual_result = not-run`, and `substrate = T1` unless noted. `T0` self-checks never produce ledger rows.

| Seed id | Case | Requirements | Scope | First gate | Blocker |
| --- | --- | --- | --- | --- | --- |
| SEED-01 | CORE-9P | `ODH-PLAN-002`, `ODH-DATA-001`–`005`, `ODH-TOPO-001`, `ODH-TOPO-003`, `ODH-TOPO-004`, `ODH-IMPL-001`, `ODH-IMPL-004`, `ODH-IMPL-005`, `ODH-ACC-001`, `ODH-ACC-003` | mandatory | R1 | estate |
| SEED-02 | CORE-9M | same set | mandatory | R1 | estate |
| SEED-03 | CORE-8P | same set | mandatory | R1 | estate |
| SEED-04 | CORE-8M | same set | mandatory | R1 | estate |
| SEED-05 | SEC-T9 | `ODH-SEC-001`, `ODH-SEC-002`, `ODH-SEC-006`, `ODH-SEC-008` | mandatory | R1 | estate |
| SEED-06 | SEC-K9 | `ODH-SEC-001`, `ODH-SEC-002`, `ODH-SEC-003`, `ODH-SEC-007`, `ODH-SEC-008` | mandatory | R1 | estate |
| SEED-07 | SEC-R9 | `ODH-SEC-003`, `ODH-SEC-004`, `ODH-SEC-005`, `ODH-SEC-009`, `ODH-OPS-005` | mandatory | R1 | estate |
| SEED-08 | SEC-R8 | same set as SEED-07 | mandatory | R1 | estate |
| SEED-09 | SEC-RX9 | `ODH-SEC-003`, `ODH-SEC-005`, `ODH-SEC-009` | mandatory | R1 | estate and the customer-operated reference KDC |
| SEED-10 | SEC-REFUSE | `ODH-SEC-003`, `ODH-SEC-005`, `ODH-PLAN-002` | mandatory | R1 | estate |
| SEED-11 | SEC-CHANGE | `ODH-SEC-008`, `ODH-OPS-004`, `ODH-OPS-008` | mandatory | R1 | estate |
| SEED-12 | HA-H9 | `ODH-RES-001`, `ODH-RES-002`, `ODH-TOPO-003` | mandatory | R1 | estate and a hypervisor runbook |
| SEED-13 | HA-C9 | `ODH-RES-002`, `ODH-SEC-001`, `ODH-SEC-007`, `ODH-OPS-008` | mandatory | R1 | estate and a hypervisor runbook |
| SEED-14 | DB-S9 | `ODH-RES-007`, `ODH-IMPL-004` | mandatory | R1 | estate |
| SEED-15 | DB-H9 | `ODH-RES-002`, `ODH-RES-007`, `ODH-IMPL-004` | mandatory | R1 | estate and a hypervisor runbook |
| SEED-16 | REC-M | `ODH-RES-007`, `ODH-IMPL-003`, `ODH-IMPL-007` | mandatory | R1 | estate |
| SEED-17 | UPG-A | `ODH-IMPL-003`, `ODH-IMPL-008`, `ODH-DIST-002` | mandatory | R1 | estate |
| SEED-18 | DELIV-OFF (EL9) | `ODH-DIST-001`–`003`, `ODH-LIC-003`, `ODH-LIC-004` | mandatory | R1 | estate |
| SEED-19 | TWO-CL | `ODH-TOPO-002`, `ODH-OPS-002`, `ODH-OPS-003` | mandatory | R1 | estate |
| SEED-20 | TRINO-A | `ODH-OPS-010`, `ODH-SUP-001`, `ODH-SUP-002` | mandatory | R1 | estate |
| SEED-21 | EC-R32 | `ODH-DATA-007`, `ODH-ACC-003` | mandatory | R1 | estate and a hypervisor runbook |
| SEED-22 | EC-R63 | `ODH-DATA-007`, `ODH-ACC-003` | mandatory | 1.0 | estate; needs a declared shape with at least nine eligible DataNodes |
| SEED-23 | AUD-M | `ODH-SEC-009`, `ODH-OPS-009` | mandatory | R1 | estate |
| SEED-24 | AUD-D | `ODH-SEC-009`, `ODH-OPS-009` | mandatory | R1 | estate |
| SEED-25 | PRIV-A | `ODH-OPS-004`, `ODH-OPS-006`, `ODH-IMPL-007` | mandatory | R1 | estate |
| SEED-26 | PRIV-B | `ODH-OPS-004`, `ODH-OPS-006`, `ODH-IMPL-007` | mandatory | R1 | estate |
| SEED-27 | ACCT (EL9) | `ODH-OPS-006`, `ODH-OPS-007`, `ODH-TOPO-004`, `ODH-IMPL-007` | mandatory | R1 | estate |
| SEED-28 | DELIV-OFF (EL8) | same set as SEED-18 | mandatory | R1 | estate |
| SEED-29 | ACCT (EL8) | same set as SEED-27 | mandatory | R1 | estate and a hypervisor runbook |

## Coverage

| Requirement family | Seeds |
| --- | --- |
| `ODH-DATA-001`–`007` | 01–04, 21, 22 |
| `ODH-TOPO-001`–`004`, `006` | 01–04, 12, 19, 27, 29 |
| `ODH-SEC-001`–`009` | 05–11, 13, 23, 24 |
| `ODH-OPS-001`–`010` | 07, 11, 13, 19, 20, 23–27, 29 |
| `ODH-RES-001`, `002`, `007` | 12–16 |
| `ODH-IMPL-001`, `003`–`005`, `007`, `008` | 01–04, 14–17, 25–27, 29 |
| `ODH-DIST-001`–`003` | 17, 18, 28 |
| `ODH-LIC-003`, `004` | 18, 28 |
| `ODH-SUP-001`, `002` | 20 |
| `ODH-ACC-001`, `003`, `004` | 01–04, 21, 22 |
| `ODH-PLAN-002` | 01–04, 10 |

Families absent from every seed are deliberate: `ODH-GOV-*` and `ODH-MIG-*` are R2 and R4, `ODH-LIC-001`/`002`/`005`/`006` and `ODH-SUP-003` belong to the 1.0 licensing and support gates, and `ODH-PLAN-001`, `003`, `005`, `006` are process requirements closed by the map itself rather than by a test.

## How the seed closes

A seed row closes when its case is `executed` at the gate shown and every requirement it carries has a pass, or when it is disposed as `pending-owner` or `no-carrier` with an approved scope note. `ODH-ACC-004` requires the disposition to name the owner and the gate it holds; a row that never ran and was never disposed blocks the gate it belongs to.
