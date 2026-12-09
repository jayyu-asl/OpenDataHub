# Desired, distributed, effective and pending-restart are four separate states

- Status: accepted
- Date: 2026-12-08
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

A Role Configuration Group change produces one recorded version, and that version is read back through four states that are stored and queried separately for each Service Role Instance: `desired`, `distributed`, `effective` and `pending_restart`. Desired is the digest of each rendered file the version computes. Distributed is the digest principal A placed on the host, staged under its own home at the literal staging path and installed from there through the emitted entry. Effective is what the host has — the digest read back from the host's configuration file, not the digest that was sent — together with the component's own report where the definition declares an `effective_probe`, and `report: none` otherwise, never a healthy reading inferred from staleness. Pending-restart is true from a successful distribution until the restart of the role instance is observed.

The four are separate columns in `configuration_instance_state`, one row per role instance, so a reader can see them disagree without arithmetic: a distribution that landed while the host file was replaced behind it, a restart that has not happened yet, a component that reports unsatisfied while the file matches. A query that collapsed them into a single "in sync" flag would be unable to say which one is false, and the operator's next action — distribute, restart, or investigate — differs with each.

Distribution is principal A's work: the Manager renders and validates, stages the rendered files under principal A's home, and runs the emitted literal `install` entry over the verified SSH route, one entry per definition, role and configuration file, with no wildcard. The privilege generator emits that entry from the role manifest's declared configuration files, so the staging path is a literal and the destination is the role's declared configuration file path; the golden files carry the entry and `visudo` parses the list. The observation the Manager records carries the file digests it placed as its evidence.

The restart is principal B's work and never travels through the Manager's SSH route. It is submitted as an intent the Agent claims through the existing attempt path, with `unit_active` as the probe and `restarted` as the desired state, which derives a unit restart for the role instance's own unit. The operation record carries both principals — the Manager's manager-side attempt with its evidence digest, and the Agent's attempt reporting the unit active after the restart — and `pending_restart` clears only when the restart intent has completed. A restart that is not observed leaves the change pending and the state surface says so, rather than reporting the change as done.

A configuration change never writes bundle activation state and a bundle change never rewrites configuration. The two are different axes: the four configuration states describe a configuration version per role instance, and `downloaded`, `verified`, `distributed_staged`, `selected_active`, `actually_running` and `validated` describe a bundle per host. Neither table is written by the other's operations, and a test plants one on each side and proves the other is untouched.

Decided on [Spec ③ — distribution, restart and four separate configuration states](https://github.com/jayyu-asl/OpenDataHub/issues/142), under [Spec ③ — Component definitions, adapters and declared configuration](https://github.com/jayyu-asl/OpenDataHub/issues/79) and the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Four stored states per role instance, each queried on its own.** Chosen: the reader sees which state is behind, and the next action follows from which one it is.
2. **One "configuration in sync" flag derived from the four.** Rejected: it cannot say whether the host differs, the restart is missing, or the component reports unsatisfied, and those have different remedies.
3. **Effective as what was distributed.** Rejected: it would report success for a distribution the host never kept, which is exactly the reading an operator must not get.
4. **The restart through the Manager's SSH route.** Rejected: the restart is the Agent's unit control under principal B; routing it through principal A would give one actor both privileges the separation exists to keep apart.
5. **Clearing the pending flag when the restart intent is submitted.** Rejected: submission is not observation; a restart that never runs would then read as done.

## Consequences

- `internal/configuration` carries `distribute.go` and `states.go`; migration `1620` adds `configuration_instance_state` on both engines.
- The effective state carries `report: satisfied`, `report: unsatisfied` or `report: none`, and `none` is never turned into a healthy reading by a later query.
- `effect.Satisfies` treats a restart intent's `unit_active` probe as satisfied when the unit answers `active`, so an observed restart completes its intent instead of staying unresolved forever.
- Drift is the comparison of the effective digest with the distributed one, per Service Role Instance and file. Detecting it and restoring it are the separate approved action owned by #143: a restore re-observes before it writes, names the observed digest it approves, carries its own operation and audit record, and a distribution refuses with `drift_pending` while a drift is open instead of overwriting a deliberate intervention.
