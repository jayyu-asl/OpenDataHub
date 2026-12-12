# R1 internal acceptance specification

Planning artifact for the internal R1 milestone of the Batch Lakehouse & Component HA release map ([#23](https://github.com/jayyu-asl/OpenDataHub/issues/23)) and its acceptance decision ([#31](https://github.com/jayyu-asl/OpenDataHub/issues/31)). PRD baseline: accepted revision `866712a335914614d4a217fc8964984915e8050e` of `PRD.md`.

Nothing here is a test result, a certification or a support publication. Every statement below is a plan until a row of the [evidence ledger](evidence-ledger.md) carries an executed run.

## What this specification freezes

| File | Freezes |
| --- | --- |
| [numeric-envelopes.md](numeric-envelopes.md) | Which numbers are contract bounds, which are measured later, and which are out of R1 |
| [cases.md](cases.md) | The admitted case inventory, its fixtures and its pass conditions |
| [evidence-ledger.md](evidence-ledger.md) | The record shape, its states, its owners and its gates |
| [ledger-seed.md](ledger-seed.md) | The 27 seeded rows that exist before any run, and the requirement coverage they close |
| [host-contract.md](host-contract.md) | Accounts, paths, and the two generated literal sudo lists a customer reviews |

How a run is executed — the host target, the plan cut by lifecycle phase, the
attestation and the ledger gate — is [docs/acceptance.md](../acceptance.md). It
also records that no guest run has executed yet.

## Substrate

Two tiers for this acceptance. No third tier is used here.

| Tier | What it is | What it may evidence |
| --- | --- | --- |
| T0 | Containers on a development machine or CI | Implementation self-check only. Never an acceptance row. |
| T1 | The virtualized acceptance guests, EL9 and EL8, resident for the whole roadmap | The four core cells and the named cases, at the fault classes below |

The evidence in this specification was produced on six virtualized guests, 3 EL8 and 3 EL9, resident for the whole roadmap. The count describes the environment the evidence came from; it is not a requirement on any other pool, and a pool that carries both floors through the fault classes below produces the same rows.

R1 and the 1.0 publication gate both execute every case on both floors. Neither floor's result stands for the other, so a case that runs on both contributes a row per floor at each gate.

This acceptance runs on virtualized guests only; physical hosts and cloud instances are not covered here. Physical host, disk, switch and rack independence is a customer-declared deployment condition, never vendor-side evidence (`ODH-TOPO-002`). A guest is not a host failure domain, so no guest can stand in for a host.

The acceptance environment provider performs every hypervisor action: guest rebuild or OS switch, power on/off/reset, snapshot revert, data-disk detach, port-group change. The agent reaches only running guests, over SSH, through an acceptance account with elevated rights. This is an acceptance account, not a product privilege model; the product's own least-privilege behaviour is what the privilege cases test.

## Fault classes

| Class | Injected by | Examples | Establishes |
| --- | --- | --- | --- |
| In-guest | agent, over SSH | `kill -9`, unit stop, `SIGSTOP`, NodeManager or DataNode loss, PostgreSQL/Patroni stop, `nftables` partition, filesystem fill, read-only remount, clock skew | Native behaviour under process, reachability and storage-condition loss |
| Hypervisor | acceptance environment provider, per runbook | guest power-off/reset, data-disk detach, port-group swap, snapshot revert | Guest loss and guest storage loss, one guest at a time |
| Never claimed | — | physical host, disk, switch, rack failure | Nothing |

Every recorded result names its tier and its fault class. A guest- or process-level fault is never recorded as a host, disk, switch or rack failure (`ODH-ACC-003`).

## Case states

| State | Meaning |
| --- | --- |
| `executed` | A run exists in the ledger with a pass or fail result |
| `pending-owner` | The case needs an action from an external owner (normally the acceptance environment provider) and has not run |
| `no-carrier` | The admitted substrate cannot produce this evidence at all; recorded as a named gap, never waived silently |

A case without a run is never recorded as passed. `pending-owner` and `no-carrier` rows stay visible in the ledger until they close or the scope is amended.

## Number classes

| Class | Rule |
| --- | --- |
| F | Hardware-independent contract bound. Frozen here. A change needs a decision, not a measurement. |
| P | Procedure and parameterisation frozen here; the value is measured on the actual estate at integration and written into the ledger with its run identity. Never written as a planning assumption. |
| N | Explicitly outside R1. Named so that its absence is a decision rather than an omission. |

No ledger cell may be empty. A P row names its producer, its fixture parameters, its measurement method and the gate it feeds.

## Owners

Accountable acceptance owners are roles, not named people, until 1.0 publication assigns names (`ODH-ACC-004`).

| Role | Accountable for |
| --- | --- |
| Platform implementation | Artifact identity, build reproducibility, deployment automation |
| Acceptance execution | Running the cases, capturing evidence, recording results |
| Security review | Identity, authorization, audit and privilege results; independent of execution |
| Release approval | Scope, gaps, `no-carrier` and `pending-owner` disposition; independent of implementation |
| Acceptance environment provider | Every hypervisor action in a runbook; external to the project |
| Delivery and licensing | Artifact/source fulfillment and legal approval; a 1.0 gate, tracked here but not closed by R1 |

## Measurement rules

- Three trials per quantitative bound, on the same case and cell, reported individually; a bound is met only if all three meet it.
- Elapsed time is measured at an independent driver with a monotonic clock, correlated to UTC native events with the recorded skew. An operator-injected fault is recorded as an operator timestamp with declared correlation uncertainty and is never the sole clock for a pass/fail bound.
- Unknown timestamps, failed fencing, duplicate output or incorrect data never pass a timing gate, however fast they were.
- Correctness precedes performance: a case that fails its data reconciliation cannot pass a duration or throughput bound.
- The compounded case runs a Manager outage, a NameNode failover and a managed PostgreSQL promotion together, and reports each sub-fault separately.

## Two-stage handoff

Stage 1 hands off everything that needs no machine: interfaces, failure and correctness rules, the evidence schema, fixture definitions and test methods. Stage 2 hands off executed runs on the actual estate. The milestone is not complete while a Stage 2 row is `pending-owner` or `no-carrier` and undisposed.

## Out of scheme

Customer workloads and shipped business DAGs, SQL or templates; physical or rack evidence; absolute performance certification; customer support terms, maintenance windows and deprecation periods, which belong to the 1.0 publication gate.
