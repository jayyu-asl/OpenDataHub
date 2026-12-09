# List A carries the entries that create the declared configuration root and the declared local-log root of a role instance

- Status: partially superseded (ADR-0018)
- Date: 2026-12-04
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

Role preparation creates the declared paths of every role instance a host is meant to carry. The emitted List A already carried the persistent-state entry of each family, `install -d -m 0750 -o <account> -g <group> /var/lib/odh/roles/*`, and the home entry of a family whose manifest says `home_required`. It carried nothing for the declared configuration root or the declared local-log root, so a host could not be prepared for a role without widening the shared list at run time, which ADR-0005 forbids.

Eight entries are added, every one literal in mode and owner, identical on every host, running as `(root)`, with the wildcard only on the leaf below a literal declared root, and with one effect note each:

- `/usr/bin/install -d -m 0755 -o root -g root /etc/odh/roles/*`, once for the whole deployment, because role configuration is a policy area: the host contract keeps root-owned executable and policy areas apart from daemon-writable state, and a role account that owned its own configuration directory could rewrite the configuration it is later judged against. Mode 0755 lets the role account traverse to the 0644 files the bundle's own configuration entry installs there.
- `/usr/bin/install -d -m 0750 -o <account> -g <group> /var/log/odh/roles/*`, once per family, because local logs are written by the role's own daemon and must be owned by the role account that writes them.

Nothing else is added. The entries are declared through the role manifest, so the generator, the coverage check, privilege preflight and the handoff packet read the same declaration, and the widening is reviewed as the golden diff of the emitted file.

The confirmed role data path is deliberately not on the list. A data path lies under a mounted data volume, which is not a declared root, so no entry with a wildcard on the leaf below a literal declared root can reach it. The directory is an operator-prepared precondition, the Manager verifies that the confirmed mount is present and that the path still lies on it, and a role whose volume is gone is refused rather than written onto the root filesystem.

Nothing here is executed evidence. This records which entries the shared list carries and why; every statement about behaviour stays a plan until a ledger row carries an executed run.

Decided on [Spec ② — accounts, homes and role paths created only when absent](https://github.com/jayyu-asl/OpenDataHub/issues/113), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Two literal entries per root, declared through the role manifest.** Chosen: the reviewed artifact is the `sudoers` file itself, the golden diff shows exactly what was widened, and the shape is the one the persistent-state entry already uses.
2. **A configuration directory owned by the role account.** Rejected: a daemon that can rewrite its own configuration directory is a daemon that can change the policy it is measured against, and the host contract keeps root-owned policy areas separate from daemon-writable state.
3. **A wildcard above the leaf, such as `/etc/odh/roles/*/conf/`.** Rejected: the admitted wildcard position is the leaf below a literal declared root; a second wildcard segment would let a caller-chosen intermediate directory reach the entry.
4. **An entry that creates the confirmed role data path.** Rejected: the path lies under a mount the deployment does not declare, so the entry would have to carry a wildcard above a caller-chosen root, which is a forbidden wildcard position.
5. **Widening at run time when a root is missing.** Rejected: the Manager never widens a list and never repairs what it did not create; a gap is closed by a reviewed change to the shared file.

## Consequences

- **The shared list stays one list.** No per-host file, no helper binary and no runtime widening; a future gap is closed by another reviewed change to this file and its golden diff.
- **A host missing one of the eight entries stops before the first change.** Role preparation compares principal A's effective privileges with the entries its plan requires, and the gap is reported as the exact missing lines.
- **Role configuration stays root-owned, state and logs stay role-owned.** The four roots remain separate, and no daemon-writable path lies inside the immutable payload root.
- **A role's data path is never created by the platform.** A confirmed data path whose mount has disappeared refuses only the role that depends on it; unrelated roles stay available.
- **The entry shapes are superseded.** ADR-0018 replaced the wildcarded configuration and log entries with one literal entry per rendered configuration directory and one per account, retired the state root and retired the fourth wildcard position, so the `conf/` leaf this ADR left for a later change no longer exists. What survives is this ADR's reason for the entries: role configuration is root-owned and policy-like, local logs belong to the account that writes them.
