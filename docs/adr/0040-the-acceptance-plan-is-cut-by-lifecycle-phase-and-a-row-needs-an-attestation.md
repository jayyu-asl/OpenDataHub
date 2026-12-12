# An acceptance run is planned by lifecycle phase, and a ledger row needs the run's attestation

- Status: accepted
- Date: 2026-12-12

The acceptance tier had a frozen case inventory and an evidence ledger, and no code that could produce either. This record fixes the two decisions that shape the code: how a run is planned, and what makes a row in the ledger evidence. Both are recorded in [docs/acceptance.md](../acceptance.md), which describes the machinery; this record states why it has this shape.

## The plan is cut by lifecycle phase

A plan is `install`, `observe`, `upgrade`, `recover`, and a case belongs to exactly one phase. The alternative was to cut the plan by requirement family, so that a plan step answers a group of `PRD.md` identifiers.

The phase cut was chosen because the host is a persistent guest that carries state between runs: a case's meaning depends on what earlier phases already did to the host, and on what a killed run left behind. A requirement-family cut would let a run start in the middle of the host's lifecycle, which on a guest is not a state anyone can declare. The phase cut also makes the reclaim step well defined: the `install` phase declares what it creates, and the next run removes exactly that before it starts. The cost is that a requirement is proven across phases rather than in one plan step; the ledger row carries exactly one requirement identifier, because a row is derived per requirement × case × run and the case names its requirements.

## A ledger row is derived from an attestation, and the gate reads files

Every run writes an attestation — floor, kernel, SELinux mode, accounts, units, packages and the run identity — and a record of the case outcomes; a ledger row is derived from them, one row per requirement × case × run, carrying the attestation's path and digest as its evidence. The alternative was to let the operator write rows by hand and review them.

The derived row was chosen because a hand-written row cannot be distinguished from a row invented after a failed run, which is the one thing the ledger exists to prevent. The gate validates the ledger from files alone: a row with `state = executed` must have an attestation for the same floor and run identity that carries the row's case, and a row at the `T0` tier is refused, so a container self-check can never become acceptance evidence ([ADR-0016](0016-t0-rows-prove-the-admission-decision-on-both-engines.md)). The cost is that the attestation must be kept beside the ledger for as long as the row is claimed; the row's digest binds it, and a rewritten attestation cannot inherit an old result.

## The guest target is proven through an injected route

The host target is one interface with a container implementation and a guest implementation over the verified SSH route. A real T1 guest run is outside this change and stays an unexecuted evidence gap: the guest implementation is exercised through an injected route, and the plan's idempotency, floor refusal and reclamation are proven on a persistent container, whose attestation says what substrate it ran on and what it does not prove. A container run is never recorded as a guest pass.

Decided on [Spec #176 — Test architecture: explicit substrate axes, a measured top, and an executable acceptance stage](https://github.com/jayyu-asl/OpenDataHub/issues/176), in its ticket [#175](https://github.com/jayyu-asl/OpenDataHub/issues/175).

## Considered options

1. **Cut the plan by lifecycle phase, derive rows from an attestation, and refuse a T0 row.** Chosen: the plan matches the lifecycle of a persistent host, and no row can exist without a run behind it.
2. **Cut the plan by requirement family.** Rejected: a run would be able to start in the middle of a host's lifecycle, and the reclaim step would have no owner for what earlier runs left.
3. **Let an operator write ledger rows and review them.** Rejected: a row would be indistinguishable from a row written after a failed run, and the reviewer would be the only gate.
4. **Validate the ledger against a live database of runs.** Rejected: the ledger is a reviewed repository artifact; a gate that needs a service cannot run on every pull request.
5. **Record a container-backed plan run as acceptance evidence.** Rejected: a container is not an admitted operating system, and the boundary [ADR-0016](0016-t0-rows-prove-the-admission-decision-on-both-engines.md) draws does not move.
6. **Wait for a T1 guest before landing the stage.** Rejected: the only place an admitted host can be proven would stay hand-driven, and nothing would check that a row came from a run at all.

## Consequences

- **A kill does not poison the next run.** The reclaim step removes the artifacts the cases declare, by name, without resetting the host, and the plan is idempotent: two consecutive runs on the same host are both green, the second's precondition being the first's end state.
- **A result is attributable.** A row names the floor, the run identity and the attestation that back it; a result on one floor never stands for another, and an executed row without an attestation fails the gate.
- **The guest gap is visible.** Every acceptance row that needs a T1 guest stays `pending-owner` / `not-run` with the owner and the gate it holds, rather than being inferred from a container run.
- **A case that cannot run says so.** A case with no executor carries a gap note, and its derived row is `pending-owner`, so an unexecuted case is counted rather than absent.
