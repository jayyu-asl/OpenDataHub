# The suite declares three substrate axes, and a case names its tier, its engine policy and its floor

- Status: accepted
- Date: 2026-12-12

Every case runs on a substrate, and until this record that substrate was a property of the directory the case lived in rather than a declaration a reader could check. Three axes describe it. The **tier** is what stands in for the real system: a package, a seam, a real engine, a container, a guest. The **engine** is which database a case runs on, one or both. The **floor** is which admitted operating system carries the case, `el8` or `el9`. A case declares all three where it is declared, and the fixture is built from the declaration; a case that leaves an axis unnamed takes the policy below, so the default is a decision rather than an accident. The three axes are independent: a case can be a process-seam case on both engines, or a host-side container case on one floor, without either fact implying the other.

## The tier axis, and what each tier may claim

| Tier | Where it lives | What it may claim | What it may not claim |
| --- | --- | --- | --- |
| Unit | `internal/<package>` | one package's contract against its own interfaces | a database, a second process, a host |
| API seam | `tests/seamA` | the HTTP surface end to end over a real store, concurrently | the manager and the agent as processes |
| Process seam | `tests/seamB` | the manager and the agent as real child processes over their own wires and durable state | an admitted operating system, a host decision |
| Schema matrix | `tests/seamD` | the engine-sensitive families on real PostgreSQL and MySQL | a wire, a unit, a host |
| Component container | `tests/t0` over `internal/containertest` | the Manager's own decisions against a real `sudo` and `visudo` in a container | an admitted host's sudo policy, a unit action's success, an operating system's behaviour |
| Host-side container | `internal/privilege` and `internal/delivery` | that a reviewed list is admitted by a real `visudo`, and that the offline repository installs into a distribution base image | that the install semantics, the SELinux behaviour or the filesystem behaviour are an admitted host's |
| Guest | the acceptance tier behind the host target | an admitted EL8 or EL9 host's own behaviour | nothing beyond the floor and the fault class the run names |
| Repository self-check | `tests/foundation`, `tests/vocabulary` | that the built binaries, the checked-in documents and the vocabulary agree with the decisions | any behaviour of a running system |

A container is never an admitted operating system, and no row of the component-container or host-side-container tier becomes acceptance evidence; that boundary is [ADR-0016](0016-t0-rows-prove-the-admission-decision-on-both-engines.md) and it does not move here. The guest tier is the only tier that can carry an acceptance row, and a case that cannot be carried there is recorded as an unexecuted gap rather than proven on a container.

## The engine axis, and the case-by-engine policy

The default is **both engines**: a case that does not say otherwise runs on PostgreSQL and on MySQL. The declared policy is that the engine-sensitive families — transactions, isolation, locking, claims, deadlocks and migration — are proven on both engines in the schema matrix (`tests/seamD`), so a case elsewhere that does not touch one of those families runs on both engines because it is cheap and because a second engine keeps the SQL binding honest. `storetest.DefaultEngines` is that policy in code; `storetest.Both` and `storetest.BothUnmigrated` run exactly the engines it names, and a case that needs one engine says so by calling `storetest.Postgres`, `storetest.MySQL` or `storetest.Create` directly.

A case may therefore drop to one engine for a stated reason — the case is about a PostgreSQL template, or about MySQL's own path — and may not drop to one engine to make a family pass. Reducing the number of both-engine cases is not a cost reduction this record permits: the policy is declared, not narrowed.

## The floor axis

The floor is an explicit parameter with the two admitted values, `el8` and `el9`, and it is carried into every gate that can vary with it. A gate that ignores the parameter is a gate that silently runs one floor and reports as if it had run both. The matrix follows from what each floor can change:

- Every floor-sensitive container gate runs both floors in every run, a pull request included: the product is released on EL8 and EL9, so a floor-only break caught after merge is a release risk, and the earlier cost-weighted schedule — `el9` in a pull request and `el8` on `main` — is superseded by that. A break on the second floor is found before merge or not at all.
- The ZooKeeper gates (the component and conformance gates, and CORE-9P in the host-side tier) follow the floor parameter like every other container gate. The component contract they claim does not move with the floor, so the second floor proves the same contract on that floor's base; CORE-9P carries a record on both floors.
- A T0 record describes one run on one floor. Neither floor's result stands for the other, and no record names two floors for one run.
- The `-race` job and `scripts/coverage.sh` stay on the default floor on purpose: they measure Go-level properties — data races and statement coverage — that the floor does not change, so a second floor would buy a second measurement of the same property at the price of a second suite.

## The database substrate behind the engine axis

A PostgreSQL case clones a migrated template instead of replaying the migration chain. `internal/store/storetest` builds the template lazily under a once-per-process guard: it creates one database, runs every migration into it, and closes the pool before anything can clone, because `CREATE DATABASE ... TEMPLATE` is legal only while nothing is connected to the source. `storetest.Fresh` then answers each case with `CREATE DATABASE <name> TEMPLATE <template>` and `storetest.Create` keeps creating an unmigrated database, so the tests that prove the migration chain still replay it. The template name is random per process, so two lanes on one server never share one, and each clone is dropped at the end of its case as before. The template itself lives until the process exits: against the throwaway pair it dies with the container, and against a long-lived server it leaves one database per test process behind, which is the cost of not owning the process that would drop it.

Two tests hold the clone to what the chain produces. The clone-fidelity test compares a clone with a freshly migrated database on tables, columns, indexes, constraints and sequence values, read from the catalogs rather than counted, and pins the boundary of that claim: `CREATE DATABASE` documents that it copies no database-level configuration and no database-level grant, so the clone carries neither and those two facts are the only ones on which the two databases may differ. The determinism test runs the chain twice into two databases and compares the same facts, so a chain that stops being deterministic is visible at the substrate rather than as a flaky case.

The measured cost of the change on the sixteen-core development machine it was made on, with two other database lanes running: a PostgreSQL case that replays the chain costs 301 ms, a case that clones the 9 MB template costs 73 ms, and the server's own `CREATE DATABASE ... TEMPLATE` of that template is 38 ms of the 73 ms while two pool opens are 19 ms of it. The baseline this record holds against, taken on the machine that motivated the specification, is 268 ms for a case that replays the chain and 25 ms for a clone. The saving is larger than one case's difference, because the chain has moved from once per case to once per test process on a suite that creates hundreds of databases.

MySQL keeps the fresh-and-migrate path, because the vendor documents no mechanism short of a second server; its cost of about 660 ms per case is **accepted and recorded here** so that it stops being chased. A MySQL case that is cheap only because it asserts less is not a saving.

A lane of the throwaway database pair is counted by a running container, not by a network name: a network left behind by a killed lane has no running container and no longer halves the parallelism of every later run, and a lane removes its own network on exit.

Decided on [Spec #176 — Test architecture: explicit substrate axes, a measured top, and an executable acceptance stage](https://github.com/jayyu-asl/OpenDataHub/issues/176), in its tickets [#173](https://github.com/jayyu-asl/OpenDataHub/issues/173) (the database substrate and this record), [#172](https://github.com/jayyu-asl/OpenDataHub/issues/172) (the floor as a container parameter), [#174](https://github.com/jayyu-asl/OpenDataHub/issues/174), [#175](https://github.com/jayyu-asl/OpenDataHub/issues/175) and [#177](https://github.com/jayyu-asl/OpenDataHub/issues/177).

## Considered options

1. **Declare the three axes and state each tier's claim boundary once, here.** Chosen: a new case can be placed by reading one table, and the substrate it runs on is a declaration rather than a property of its directory.
2. **Leave the tier implicit in package layout and write down only the engine policy.** Rejected: the layout already answers where a case lives but not what it may claim, and the claim is what a reader needs when deciding whether a passing case means anything about a host.
3. **Default every case to one engine and run both only in the schema matrix.** Rejected: it would quietly weaken the SQL binding across the suite to buy time, and no assertion may be weakened by a substrate change.
4. **Let a case choose one engine whenever the second is inconvenient.** Rejected: a case-by-case choice makes an omission indistinguishable from a decision, which is the accident this record is meant to end.
5. **Run every floor-sensitive gate on both floors in every run, a pull request included.** Chosen: the product is released on both floors, so a break on the second floor found after merge is a release risk; the price is one cached base layer per floor and a second run of the host-side suite. This supersedes an earlier cost-weighted schedule that ran the expensive gates on `el9` in a pull request and `el8` on `main` only, which left the second floor unproven until after merge.
6. **Build a MySQL template from a second server.** Rejected: the vendor documents no clone mechanism short of starting a second `mysqld`, which costs more than the migration it replaces, and the accepted cost is recorded above instead.
7. **Clone the PostgreSQL template with a schema-only dump and restore.** Rejected: a restore rebuilds the catalog rather than copying the database, so it can lose sequence state and database-level facts quietly, which is the failure the fidelity test exists to catch.

## Consequences

- **A case's substrate is readable where the case is.** The tier, the engine policy and the floor are named at the declaration, so a case that runs on one engine or one floor says why by naming it, and a reviewer can tell a decision from an omission.
- **The database-backed tier becomes cheap without asserting less.** A PostgreSQL case pays the clone rather than the chain, the chain runs once per test process, and the two new tests hold the clone to what the chain produces, including the facts `CREATE DATABASE` does not copy.
- **MySQL's cost is a decision.** About 660 ms per case stays, and the only way it moves is a mechanism the vendor documents — a change that needs this record amended rather than a case that quietly stops running on MySQL.
- **The floor cannot be assumed.** A gate that wants to claim a floor must carry the floor parameter; a result on `el9` never stands for `el8`, and a T0 record names one floor for one run. Every floor-sensitive container gate is run on both floors in every run, so a pull request proves what the release depends on, at the cost of one base layer per floor and a second host-side suite run.
- **One database per test process is left behind on a long-lived server.** The template is not dropped at process exit because the test helper does not own the process; with the throwaway pair the container takes it, and elsewhere it is one named database per run rather than one per case.
- **A killed lane stops throttling the next one.** Lane counting follows running containers, so a stale network no longer halves the parallelism of every run after it.
