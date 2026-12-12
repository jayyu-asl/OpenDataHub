# T0 implementation self-check — ACCT on the EL8 floor

case: ACCT
tier: T0
substrate: the EL8 floor (rockylinux:8), containers on a developer workstation or CI, one management database process per engine and one container with real sudo, a bind-mounted data directory and CAP_SYS_ADMIN so that a mount can be dropped; container sudo behaviour is not the admitted operating system's behaviour and the container's mount table is not an admitted host's
fault_class: none
engines: postgres, mysql
what_it_proves: Executed as the manager account in a container with real sudo, an account, its home and the declared role paths are created only when absent and with their declared owner, group and mode, an existing account is reused untouched, a previously owned path, a missing required home, a UID conflict and a GID conflict are reported and never repaired, the independent role instance on the same host still completes, and a confirmed role data path is verified against the mounts the host actually has, refusing only the dependent role when the mount is dropped or the path is absent.
what_it_does_not_prove: The admitted operating system's account, mount or sudo behaviour, or any accepted-estate result: the container's users, mount table and sudo build are not those of the admitted host its floor names, the route that carries the Manager's commands is a stand-in for the verified SSH route, and the container's overlay root filesystem is not a customer's data disk.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:18:00Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/ACCT ./tests/t0

## Observed

- postgres: as odh-manager in a container with real sudo the admitted manager's list entries created the odh-hdfs account, its home /var/lib/odh-hdfs and the literal configuration directory of namenode and log directory of odh-hdfs, and created no home for odh-zookeeper, whose family declares none
- postgres: an existing account was reused untouched with no privileged command but the reads of the effective privileges, an existing configuration directory with another mode was refused with path_conflict and left as it was, and a missing required home was reported as home_absent and never repaired
- postgres: a UID held by another account was refused with uid_conflict and a GID held by another declared group with gid_conflict, while the independent role instance on the same host completed
- postgres: the data path confirmed on the mount the host actually has was verified before any change, a mount dropped after enrollment refused only the dependent role with mount_absent while the pathname stayed present, and a removed data path was refused with data_path_absent without the platform creating it
- mysql: as odh-manager in a container with real sudo the admitted manager's list entries created the odh-hdfs account, its home /var/lib/odh-hdfs and the literal configuration directory of namenode and log directory of odh-hdfs, and created no home for odh-zookeeper, whose family declares none
- mysql: an existing account was reused untouched with no privileged command but the reads of the effective privileges, an existing configuration directory with another mode was refused with path_conflict and left as it was, and a missing required home was reported as home_absent and never repaired
- mysql: a UID held by another account was refused with uid_conflict and a GID held by another declared group with gid_conflict, while the independent role instance on the same host completed
- mysql: the data path confirmed on the mount the host actually has was verified before any change, a mount dropped after enrollment refused only the dependent role with mount_absent while the pathname stayed present, and a removed data path was refused with data_path_absent without the platform creating it
