# The platform creates a native, fully literal directory layout

- Status: accepted
- Date: 2026-12-05
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

Every directory the platform creates is now a literal path. Nothing it creates carries a wildcard, a cluster name or a role-instance id, so the shared List A names the same directories on every host and no entry needs a leaf the caller chooses. This records the layout decision taken for issue #127 ("Spec ② — decide the directory-creation wildcard under the declared role roots") and, with it, the resolution of issue #122 ("the configuration leaf `/etc/odh/roles/<role-instance-id>/conf/` can be created").

| What | Path | Mode | Owner |
| --- | --- | --- | --- |
| component role configuration | `/etc/<artifact>/<role>/conf`, for example `/etc/hadoop/namenode/conf` and `/etc/hive/hive-metastore/conf` | 0755 | root:root |
| Manager configuration | `/etc/odh-manager/conf` | 0755 | root:root |
| Manager trust and certificates | `/etc/odh-manager/ca` | 0755 | root:root |
| Agent configuration | `/etc/odh-agent/conf` | 0755 | root:root |
| Agent trust and certificates | `/etc/odh-agent/ca` | 0755 | root:root |
| component local logs | `/var/log/<account>`, one per family account | 0750 | the family account |
| management logs | `/var/log/odh-manager`, `/var/log/odh-agent` | 0750 | the management account |
| account home | `/var/lib/<account>`, only where `home_required` is declared | 0750 | the family account |
| Agent state and token | `/var/lib/odh-agent`, token `/var/lib/odh-agent/enrollment-token` | 0750, 0400 | odh-agent |
| principal A staging | `/var/lib/odh-manager/bootstrap` | 0700 | odh-manager |

The role manifest declares two path templates, `config: "/etc/{artifact}/{role}/conf"` and `log: "/var/log/{account}"`, and the generator renders one concrete directory per (artifact, role) and one per account. The management roles declare their own four directories literally, because a singleton has no role segment below its artifact. `roots.state` is retired with `/var/lib/odh/roles/**`, and `/etc/odh`, `/var/lib/odh/manager` and `/var/lib/odh/agent` stop being created. The `state` root is retired because nothing in the product ever wrote into it: a component's local persistent content is its home when the manifest requires one, otherwise an operator-confirmed data path, which the platform verifies and never creates.

`role_instance_id` stays what it is: the identity of a role instance in the handoff ledger and in operation step names. It appears in no filesystem path, so the configuration directory of a NameNode on two clusters is the same literal path, and the service on the host decides which instance it serves.

## Issue #122 is resolved, not deferred

ADR-0013 recorded that the bundle configuration entry installed into `/etc/odh/roles/*/conf/` and that the `conf/` leaf needed another reviewed change, because `install -d … /etc/odh/roles/*/conf/` would place a wildcard above the leaf. That leaf no longer exists. The configuration directory is literal and is created by a List A entry with a literal mode and owner, so the bundle configuration entry has a literal destination and no wildcard above any leaf. Nothing needs a bounded wildcard because there is no wildcard: an existing configuration directory whose owner, group or mode differs from the declaration is reported and refused, never repaired, and the refusal is executed evidence in the `ACCT` self-check.

## Wildcard positions are three again

The manifest's `wildcards[]` loses `role_directory_creation` (once per root that carried a role directory) and `role_configuration_destination`. What remains is the spec's three admitted positions:

- **W1** — the variable-count role unit, one declaration per variable-count role.
- **W2** — the digest-verified bundle subtree install. The wildcard is now source-only: `install -m 0644 <payload-root>/<bundle-identity>/etc/* /etc/<artifact>/<role>/conf/`. ADR-0017 could say the destination leaf was wildcarded; it no longer is.
- **W3** — the offline repository install.

The fourth position is retired, not accepted. The generator still refuses any wildcard argument whose shape the manifest does not declare, and the test that pins the emitted wildcard shapes keeps its literal expectation, so a generator change that adds a shape fails even after the goldens are regenerated.

## Bootstrap placements follow the layout

- `/etc/odh-agent/conf/odh-agent.yaml` 0640 odh-agent
- `/etc/odh-agent/ca/ca.pem` 0644 odh-agent
- `/etc/odh-agent/conf/role-manifest.json` 0644 odh-agent
- `/etc/odh-agent/conf/role-manifest.schema.json` 0644 odh-agent
- `/var/lib/odh-agent/enrollment-token` 0400 odh-agent

The staging directory `/var/lib/odh-manager/bootstrap` is unchanged. The role manifest remains the authority for every destination: bootstrap places a file only into a directory the manifest declares, and the Agent's own configuration names those paths because it is generated from the same declaration.

Nothing here is executed evidence. This records which directories the platform creates and which paths the shared lists carry; every statement about behaviour stays a plan until a ledger row carries an executed run.

Decided on [Spec ② — decide the directory-creation wildcard under the declared role roots](https://github.com/jayyu-asl/OpenDataHub/issues/127), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **A literal, native layout with template-rendered component directories.** Chosen: every directory entry is literal, so the shared list stays one file for the whole deployment, the wildcard count returns to the spec's three, and configuration can land.
2. **Admit the directory-creation leaf wildcard as a fourth position with its bound stated.** This was ADR-0017's reading while the layout was undecided. Rejected here: the spec admits three positions, and a wildcard on the leaf below `/etc` lets a caller-chosen segment reach a directory the deployment never declared.
3. **A cluster-free leaf, one literal entry per fixed instance.** Rejected: it makes the leaf `namenode-nn1` and contradicts the host contract's rule that an instance is scoped to its cluster and never inferred from a basename.
4. **One list per cluster.** Rejected: the contract is one List A and one List B for the whole deployment, identical on every host.
5. **Keeping the state root and creating it only when a role needs it.** Rejected: nothing writes into it, so the root would exist only to be filled by a future decision that would have to place it somewhere anyway.

## Consequences

- **The golden diff is the review.** `contracts/privilege/golden` stops carrying any `install -d` with a wildcard and gains one entry per configuration directory and per log directory, plus the four management directories and the two bootstrap directories.
- **A host that already has one of these directories with another owner or mode stops before the first change.** Role preparation compares what it finds with the declaration and refuses rather than repairing, and the executed `ACCT` self-check proves it in a container.
- **The handoff packet's boundary stops naming a state root.** It carries the declared configuration directories and log directories as literal lists, and the per-role ledger keeps `role_instance_id` as identity while listing the literal directories the role gets.
- **Two documents change with the layout.** The role manifest and its schema are placed documents, so their pinned digests move with this decision; the drift test that recomputes them fails loudly until both the pins and the distribution's `placed_documents` are updated in the same change.
- **ADR-0013's last consequence is superseded.** The configuration and log entries it added now carry literal paths; ADR-0017's reading of the directory-creation leaf is superseded by this decision.
