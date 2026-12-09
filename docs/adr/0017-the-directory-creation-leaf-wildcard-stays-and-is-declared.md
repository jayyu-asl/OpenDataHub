# The directory-creation leaf wildcard stays on List A, and every emitted wildcard shape is declared in the role manifest

- Status: superseded by ADR-0018
- Date: 2026-12-05
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

The spec admits three wildcard positions: the variable-count role unit, the bundle subtree install and the offline repository install. The host contract's own List A carries a fourth shape — `install -d` with a wildcard on the leaf below a literal declared root, `/var/lib/odh/roles/*`, `/var/log/odh/roles/*` and `/etc/odh/roles/*` — from ADR-0013, plus the `/etc/odh/roles/*/conf/` destination the bundle configuration entry installs into. A review found the gap between the two: the shape was emitted and audited but absent from the role manifest's `wildcards[]`, so the declaration did not match the emission and a generator change that added a shape would have been invisible.

The shape stays. Two ways of removing it were considered and rejected:

- **A cluster-free directory leaf.** The emitted list is one deployment-wide file, so a literal entry cannot name the cluster, while role preparation creates `base + "/" + <role-instance-id>` where the id is scoped to its cluster. Emitting literal entries per fixed instance would force the leaf to become `namenode-nn1`, which contradicts the host contract's rule that the instance is scoped to its cluster and never inferred from a basename, and the spec's `<role-instance-id>` layout.
- **One list per cluster.** That contradicts "one List A and one List B for the whole deployment, identical on every host".

Closing the gap therefore needs a spec-level decision and is tracked as issue #127 ("Spec ② — decide the directory-creation wildcard under the declared role roots"); this ADR records the reading, it does not accept the fourth position as one of the three.

What changes is that declaration and emission are the same set. The role manifest declares two further positions — `role_directory_creation`, once per root that carries a role directory (`state`, `log`, `config`), and `role_configuration_destination` — and the generator refuses any wildcard argument whose shape the manifest does not declare. The emitted entries, their order and the goldens are unchanged by this decision: no entry is widened and none is narrowed.

A test in `internal/privilege` pins the set of emitted shapes as a literal in the test rather than deriving it from the generator, so a generator change that adds a shape fails even after the goldens are regenerated.

Nothing here is executed evidence. This records which shapes the shared list carries and why; every statement about behaviour stays a plan until a ledger row carries an executed run.

## Superseded

ADR-0018 retires the fourth position. The platform now creates a native, fully literal layout — `/etc/<artifact>/<role>/conf`, `/var/log/<account>` and the four management directories — so no emitted directory entry carries a wildcard and no entry installs into a destination with a wildcard above the leaf. The requirement this ADR established survives: the role manifest declares every wildcard shape the generator emits, and an undeclared shape is refused.

## Considered options

1. **Keep the leaf wildcard and declare every emitted shape.** Chosen: the emitted file does not change, the reviewed golden diff stays empty, and the declaration becomes the same set as the emission.
2. **Literal entries per fixed instance.** Rejected: it needs a cluster-free leaf, which is a layout change the host contract and the spec both forbid without their own decision.
3. **A per-cluster list.** Rejected: the shared list is one list for the whole deployment.
4. **Leaving the shape undeclared.** Rejected: an undeclared shape is a shape no review sees, and the audit then admits more than the manifest says.

## Consequences

- **The emitted lists are byte-identical.** The goldens do not change, so this decision widens nothing.
- **A manifest that declares a shape the generator never emits, or omits one it does, fails.** The generator refuses an undeclared wildcard argument and the property test pins the emitted set.
- **The fourth position is visible, not accepted.** The handoff packet states the emitted wildcard entries and the declarations that carry them; closing the gap between the spec's three positions and the host contract's List A is tracked as issue #127.
