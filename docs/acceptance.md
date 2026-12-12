# Acceptance plans: how a run is executed and what it proves

The acceptance tier is the only tier that can evidence an admitted operating
system. This document describes how its stage is executed: one host target, a plan
cut by lifecycle phase, a run that attests the host it ran on, and a ledger row
derived from that attestation. The case inventory itself stays in
[docs/r1/acceptance](r1/acceptance/README.md); this file describes the machinery
around it.

**No guest run has executed.** The guest target, the plan runner, the attestation
and the ledger gate are code and tests here, and the only runs that exist are the
container-backed ones that prove the machinery. The ledger holds no row at all: its
[seed](r1/acceptance/ledger-seed.md) carries every case as `pending-owner` /
`not-run`, and nothing in this change records a guest pass.

## The host target

One interface carries a scenario on both substrates. It is fixed by
[Spec #176](https://github.com/jayyu-asl/OpenDataHub/issues/176):

```go
type HostTarget interface {
    Exec(ctx context.Context, user string, stdin []byte, argv []string) (sshroute.Result, error)
    Stage(name string, content []byte)
    InstallFile(name, destination string, content []byte, mode string)
    AccountOf(name string) string
}
```

Two implementations satisfy it:

- **Container** (`tests/t0`): today's `docker exec` route, moved behind the
  interface. It is the substrate the container-backed plan and scenario tests run
  on, and it proves nothing about an admitted operating system.
- **Guest** (`internal/acceptance.Guest`): binds the verified route
  `internal/sshroute.Dial` returns through an injected `Dialer`. `Exec` as any
  other user is expressed as `sudo -n -u <user> -- <argv>` on the verified route,
  the way an acceptance account with elevated rights reaches a guest. `InstallFile`
  stages through `tee` and places the file with `install`, so `Stage` never assumes
  a bind mount.

The scenario bodies in `tests/t0` take the interface, not the container. What they
assert about *observation* — the commands the run executed, the privileged reads,
the addresses it dialled, whether the route could carry a command — lives in the
test tier, not in either implementation: the container target reports the commands
it executes through a test-only hook, and a guest run is observed by wrapping the
route the guest dials, so one recorder serves both substrates and the four-method
surface stays clean. The target carries nothing a test needs.

## The plan

A plan is cut **by lifecycle phase**: `install`, `observe`, `upgrade`, `recover`.
A case belongs to exactly one phase, so a ledger row finds its plan step through
its case, and a phase is an ordered list of cases rather than a second requirement
mapping.

```go
type Plan struct {
    ID         string
    Floor      Floor    // el8 or el9
    Acceptance bool // the cases are acceptance cases, so the run derives ledger rows
    Cases      []Case
    EndState   EndState
}

type Case struct {
    ID                   string
    Phase                Phase
    Requirements         []string
    SourceDecision       string
    Scope                string
    PathAndConfiguration string
    Topology             string
    FaultClass           string
    Fixture              string
    ExpectedResult       string
    NumericGate          string
    OwnerRole            string
    TechnicalApproval    string
    Creates              []string   // the artifacts this case creates, reclaimed by name
    GapNote              string     // why a case that cannot run is not run
    Run                  func(ctx context.Context, host HostTarget) error
}
```

A case that creates something declares it in `Creates`. A case without a `Run` is
declared but not executable, and its `GapNote` names the owner and the gate it
holds; the runner records it `not-run` and the derived row is `pending-owner`.

A plan that declares `Acceptance` carries cases of
[cases.md](r1/acceptance/cases.md), and every per-case field of the
[ledger row](r1/acceptance/evidence-ledger.md) is declared with the case: the
requirements it answers, the decision that fixes it, its scope, path and
configuration, topology, fault class, fixture, expected result, numeric gate,
accountable role and technical approval. A case that leaves one of them undeclared
is refused when the rows are derived, because the alternative is a row whose cell is
invented. A plan that does not declare `Acceptance` — the host contract is one — is
the substrate's own contract: it writes an attestation and a record, and it derives
no ledger row.

The **substrate tier is not a field a caller sets**: `acceptance.TierOf` reads it
from the host target the run addressed. The guest target is `T1`; every other
target is `T0`, including the container, so a run cannot claim a tier its substrate
does not have.

## What a run does

`internal/acceptance.Runner` executes one plan against one host:

1. takes the guest lease (see below);
2. captures the pre-run state: floor, kernel, SELinux mode, accounts, units and
   packages, with each probe the substrate cannot answer named in `Missing`;
3. **refuses a floor that does not match the declaration** before changing
   anything, so an EL9 result can never be recorded as EL8;
4. reclaims the plan's declared artifacts by name (`rm -rf` on the paths the cases
   declare), so a killed run's residue is removed without resetting the host;
5. executes the cases in phase order, stopping at the first failure;
6. captures the post-run state;
7. asserts the plan's declared end state: declared accounts present, declared
   units and packages present, declared paths at their declared owner, group and
   mode;
8. writes the run's attestation and record.

The plan is **idempotent**: a case is written to reach its declared state rather
than to assume it, so two consecutive runs on the same host are both green and the
second run's pre-run state is the first run's end state. That is the check a
persistent guest is held to.

A **lease** per guest (`internal/acceptance.Lease`, an advisory `flock` on a file
named after the host) serialises two runs off one host: a second run waits for the
first to release it rather than fighting it for the same accounts and paths.

## The attestation, the record and the row

Each run writes two files into the attestation directory:

- `<run-identity>.attestation.json` — floor, kernel, SELinux mode, accounts,
  units, packages, the probes the substrate could not answer, the artifact and
  runtime the run exercised, the run identity (UTC date, sequence, driver), the
  substrate tier the target implies and a `what_it_does_not_prove` statement;
- `<run-identity>.record.json` — the pre-run and post-run state and one outcome
  per case (`pass`, `fail`, `not-run` with its gap).

A ledger row is derived from them, **one row per requirement × case × run**, in the
shape [evidence-ledger.md](r1/acceptance/evidence-ledger.md) freezes: a case that
answers nine requirements contributes nine rows, each naming its own requirement and
its own row identifier, so a requirement is never a list inside a cell. The row
carries the case declaration for everything the case fixes and the attestation for
everything the run fixed — floor, run identity, artifact and runtime, evidence
location — and the attestation's path and digest as its evidence location. The gate
recomputes that digest when the artifact is readable locally, so a rewritten
attestation cannot inherit an old result.

## Running a plan

```sh
odh-acceptance \
  --host acceptance-guest-1.example.test \
  --user acceptance \
  --key ~/.ssh/id_ed25519 \
  --fingerprint SHA256:... \
  --floor el9 \
  --attestations /var/lib/odh-acceptance/attestations \
  --leases /var/lib/odh-acceptance/leases
```

The command connects over the verified route, takes the guest's lease, runs the
plan and prints the attestation's path, the run identity, the artifact and runtime
it recorded and one line per case outcome. Rows are appended to the ledger by hand,
because the ledger is a reviewed repository artifact and a run does not rewrite it.
The run's identity follows the runs already attested for the day and driver, so a
repeated run adds a row and never overwrites one.

The plan this command carries today is `host-contract`: it installs the emitted
manager's and agent's lists through the host target, verifies them with `visudo`,
reads them back, and asserts that the staging directory of a killed run is gone
after the reclaim. It is the substrate's own contract rather than an R1 case, so it
**derives no ledger row**: its cases are not cases of
[cases.md](r1/acceptance/cases.md), and the ledger's rows belong to the cases there.
The upgrade phase and the acceptance cases themselves are declared in the plan's
record with their gaps, because they need the acceptance environment provider's
guests and runbooks, not code.

## What a run proves, and what it does not

| A run proves | A run does not prove |
| --- | --- |
| That the plan's cases reached their declared end state on the host the run addressed, at the floor the attestation names | Anything about a floor other than the one attested; an EL8 row never borrows an EL9 result |
| The host facts the attestation records: floor, kernel, SELinux mode, accounts, units, packages | Anything the attestation lists under `Missing`, which is a probe the substrate could not answer |
| That every executed row has an attestation for the same floor and run identity | That a `pending-owner` row passed; it did not run and still holds its gate |
| That the plan is idempotent and reclaims its own artifacts by name on the substrate it ran on | That a container run is acceptance evidence: a container is never an admitted operating system ([ADR-0016](adr/0016-t0-rows-prove-the-admission-decision-on-both-engines.md)) |

A container-backed run of the same plan proves the machinery — floor refusal,
reclamation, phase order, end-state assertion, attestation and derived rows — and
says so in its attestation's `what_it_does_not_prove`: the container's users,
units and sudo build are not an admitted host's, and no guest run has executed.

A T0 self-check that carries an acceptance case's name carries the **component
contract**, not that case's floor evidence. The ZooKeeper self-check runs on both
floors and is recorded on both, and neither record is evidence for an acceptance
case: only an admitted guest can carry one. The EL8 acceptance case behind it,
`CORE-8P`, has no container stand-in at all, and no container run is offered as
one.

## The ledger gate

`internal/acceptance.LoadLedger` reads the repository's evidence ledger, its seed
and the attestations beside it, and validates the rows from files alone:

- every row fills all of its cells, names a known floor, tier, state, result, scope
  and fault class, and carries a stable, unreused `ledger_id`;
- every row names a case the [seed](r1/acceptance/ledger-seed.md) carries: a row of
  a case the seed does not hold is refused, so the seed is loaded rather than
  assumed;
- a row with `state = executed` requires an attestation of the **same floor and
  run identity** that carries the row's case; the attestation must be a `T1`
  attestation;
- a row with `state = executed` carries the digest of its evidence, and the gate
  recomputes it and refuses a mismatch whenever the artifact is a readable local
  file. Outside the checkout the digest can only be carried, not verified, which is
  the boundary the ledger states;
- a row that never ran names its gap, and so does a row that did not pass;
- a `substrate_tier` of `T0` is refused, and so is a pasted T0 record: a T0
  self-check is never a ledger row. `tests/t0/records_test.go` keeps the other
  half of that boundary.

The `## Rows` table of [evidence-ledger.md](r1/acceptance/evidence-ledger.md) is
the machine-readable half of the ledger, and it carries exactly the fields the
frozen field table above it describes; a test holds the two to the same list. It
has **no row today**: no guest run has executed, and the planning half of the
handoff is [ledger-seed.md](r1/acceptance/ledger-seed.md), whose cases are seeded
and which the gate now reads.

## One wiring

The manager's services are assembled once, by `app.NewServices`, and both the
product and the test tiers call it. `app.Run` — the constructor `cmd/controller`
starts — loads the configuration, opens and migrates the database, takes the
Controller Epoch, reads the role manifest and the distribution pins, and then hands
`app.NewServices` the values it has: the database, the epoch authority, the
manifest, whether the privilege preflight is part of this deployment, the retry
policy, the coverage gate, the version and the authentication policy.
`internal/app/apptest` is a thin wrapper over the same constructor that adds only
test seams — a lease duration, a clock for the compatibility service and a session
policy short enough for a test — and turns the result into the dependencies the API
is built from. The API seam's fixture and the host-side tier's fixture both
construct the manager through it, so a service added to the manager is one edit and
the product and the two tiers cannot drift.

What stays separate is everything that needs a file, a listener or an identity:
the configuration and the distribution manifests, the keystore, the database open
and migration, the epoch take, the bootstrap, role-preparation, delivery,
component, configuration, handoff and coverage services built from those sources,
the HTTP and gRPC listeners and the agent channel's TLS. Those are the product's
start-up path, and the process seam exercises exactly that path by starting the
production `cmd/controller` and `cmd/agent`; giving the test tiers that path would
mean a production change to how the commands are constructed, or a test-only import
in production, which this change does not make. What is shared is the assembly of
the manager's services and the registry built from them; what is not shared is the
start-up path around it, which is deliberately the production one.
