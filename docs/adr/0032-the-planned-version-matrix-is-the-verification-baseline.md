# The planned version matrix is the verification baseline, and a deviation is a recorded decision

- Status: partially superseded (ADR-0035)
- Date: 2026-12-09
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

The distribution manifest is the one document that pins a Platform Distribution release: the application, the Agent, every definition, every executable adapter, every component bundle and every runtime, and the admitted operating-system and architecture cells ([ADR-0007](0007-bundle-identity-is-its-content-digest.md), [issue #114](https://github.com/jayyu-asl/OpenDataHub/issues/114)). The versions it carries are the release plan. The plan is not evidence: the research notes record what upstream published on a date, the planning issues chose a matrix, and none of it is verified until a run proves it. The plan is what verification is run against.

A version in that matrix moves only when a verification shows the planned one cannot be used, and the move is a decision with a record. The record states the planned version, what the verification showed (the failing test, ledger row, upstream defect or benchmark), the replacement, why the replacement is compatible with the rest of the matrix (JDK band, client/server pairs, engine integration, packaging), the decision ticket or ADR, the date, and every artefact changed with it. The manifest, the definition that references the artifact, the executable adapter, the agent pins, the distribution `placed_documents`, the privilege goldens, the tests and the T0 record move in one change; a definition or adapter cannot float to a version the manifest does not pin. A release candidate that happens to build is not by itself a reason to rewrite the plan.

Silent alignment is the failure this decision forecloses. A later lane that finds the manifest disagreeing with the planned matrix must raise the decision, not edit the manifest to whatever its own test used. Spec ③ is the worked example: the distribution manifest carried ZooKeeper 3.9.3 as a plan stand-in, the ZooKeeper adapter first used 3.9.2 in its container, and the two-axis review aligned the goldens and the record to the manifest's 3.9.3 — internally consistent, but consistent with a stale value that no decision had chosen. The same manifest pins Hive 4.0.1 against a planned 4.2.1, Trino 468 against 484, Airflow 2.10.5 against 3.4.0, Ranger 2.6.0 against 2.9.0, and carries no Spark, Iceberg, JDK or CPython artifact at all; none of those differences has a record. They are stale draft values, not deviations.

The records live where the repository already keeps decisions: the decision ticket carries the deviation with its evidence, the ADR carries a change to the rule or to the matrix itself, and the research notes stay dated evidence that is not rewritten. A build test compares the manifest's versions with the planned matrix and fails on an unrecorded drift. The manifest remains the single bill of materials; a second table beside it would be a second source of truth and is rejected below.

Decided on [Spec ③ follow-ups — principal-B drain path, drift approval, state-table keying, and the ZooKeeper version pin](https://github.com/jayyu-asl/OpenDataHub/issues/148), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76). The correction this decision requires is tracked as [Restore the distribution manifest to the planned R1 version matrix and record every deviation](https://github.com/jayyu-asl/OpenDataHub/issues/149).

## Considered options

1. **The planned matrix is the baseline; deviations are recorded.** Chosen: it keeps the plan comparable with the evidence, makes every move attributable to a run, and leaves the manifest as the one BOM every lane resolves through.
2. **Pin whatever the latest verified build uses.** Rejected: it turns a build artefact into the plan. The previous plan disappears, no run can show what was expected, and a regression in a component silently becomes the new intent.
3. **Let each component lane pin its own version.** Rejected: it removes the single bill of materials that [ADR-0007](0007-bundle-identity-is-its-content-digest.md) and [ADR-0014](0014-the-distribution-manifest-pins-the-documents-it-places.md) rely on, and it reproduces exactly the inheritance failure observed between spec ② and spec ③.
4. **Keep a separate version-matrix document beside the manifest.** Rejected: two documents would state the same identities, and the one that is not pinned or verified would drift. The manifest already is the BOM; the planned values and their deviation records belong in it and in the linked decision.

## Consequences

- The current manifest is a stale plan, not a release bill of materials. It must be restored to the planned matrix, with the missing Spark, Iceberg, JDK and CPython artefacts added, under [#149](https://github.com/jayyu-asl/OpenDataHub/issues/149); until then no lane may cite its versions as verified.
- Every component version is a hypothesis until a run proves it. A failure produces a deviation record, not a quiet edit; the replacement is verified against the rest of the matrix before the manifest changes.
- A build test fails on any manifest version that differs from the planned matrix without a linked deviation record, so the rule is enforced where the last two were missed.
- The worked example (ZooKeeper 3.9.3 in the manifest against a planned 3.10, with the adapter aligned to the stale value) is recorded here so the next lane recognises the shape rather than repeating it.
