# T0 implementation self-check — PRIV-A on the EL9 floor

case: PRIV-A
tier: T0
substrate: the EL9 floor (rockylinux:9), containers on a developer workstation or CI, one management database process per engine and one container with real sudo and visudo carrying the emitted lists; container sudo behaviour is not the admitted operating system's behaviour
fault_class: none
engines: postgres, mysql
what_it_proves: Executed as the manager account in a container with real sudo, the admitted manager's list installation entries create the role account, its home and the declared role paths with their declared owner, group and mode, an Agent-only action and an unapproved action are refused by the host's own sudo with no protected state written, and a removed entry refuses the preparation before the first change and names the exact line to add.
what_it_does_not_prove: The admitted operating system's sudo policy or any accepted-estate result: the container's sudo build, defaults and listpw behaviour are not those of an admitted EL8 or EL9 host, no unit action is executed because the container has no systemd as init, and the route that carries the Manager's commands is a stand-in for the verified SSH route.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:14:31Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/PRIV-A ./tests/t0

## Observed

- postgres: in a container with real sudo and visudo the emitted manager's and agent's lists parsed, and the Manager addressed node-a.example.test as odh-manager with the pinned fingerprint
- postgres: the admitted installation entries of the manager's list created the odh-hdfs account, its home /var/lib/odh-hdfs and the literal configuration and log directories of the role with their declared owner, group and mode, and every privileged command was admitted by the emitted list
- postgres: as odh-manager an Agent-only unit control and an unapproved install were both refused by sudo, and no unit file appeared in the protected directory
- postgres: removing the line for /usr/sbin/useradd --system --no-create-home --gid odh-hdfs --home-dir /var/lib/odh-hdfs --shell /sbin/nologin odh-hdfs from the installed manager's list refused the preparation before the first change, named that exact line, and ran no privileged command but the read
- mysql: in a container with real sudo and visudo the emitted manager's and agent's lists parsed, and the Manager addressed node-a.example.test as odh-manager with the pinned fingerprint
- mysql: the admitted installation entries of the manager's list created the odh-hdfs account, its home /var/lib/odh-hdfs and the literal configuration and log directories of the role with their declared owner, group and mode, and every privileged command was admitted by the emitted list
- mysql: as odh-manager an Agent-only unit control and an unapproved install were both refused by sudo, and no unit file appeared in the protected directory
- mysql: removing the line for /usr/sbin/useradd --system --no-create-home --gid odh-hdfs --home-dir /var/lib/odh-hdfs --shell /sbin/nologin odh-hdfs from the installed manager's list refused the preparation before the first change, named that exact line, and ran no privileged command but the read
