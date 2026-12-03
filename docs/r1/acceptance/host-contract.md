# Host contract: accounts, paths and the two privilege lists

What a managed host must look like, what the two privileged principals may do, and what the agent needs root for. This is the input a customer's administrator turns into `visudo` entries; the product never edits `sudoers` itself.

## Principals

| Principal | Who it is | Scope |
| --- | --- | --- |
| **A** | The installation principal. The Manager itself runs as A on the Manager host; on every other host A executes the approved installation on the Manager's behalf over the verified SSH route | Installation only: packages, accounts, directories, payloads, units, agent start |
| **B** | `odh-agent`, a non-root system account running the Agent service | Routine role actions only. Never A's installation authority |
| **Role accounts** | Per-service non-login accounts, listed below | Own one service's processes, configuration and state |
| **Acceptance account** | A human or automation account with elevated rights, used only on the acceptance estate | Not a product model. The product's own least privilege is what `PRIV-A`, `PRIV-B` and `ACCT` test |

A and B are distinct host principals with independently scoped lists. A's list is not copied to B, and no path widens one into the other.

## The helper boundary

One root-owned executable, `/usr/libexec/odh/hostctl`, carries every privileged effect. It takes a subcommand and a typed JSON request on stdin, validates the request against a root-owned registry, and performs a fixed mapping. It accepts no shell, executable path, script, package name, run-as identity, filesystem path or systemd unit name from its caller, so a compromised Agent cannot ask for one.

- Registry: `/etc/odh/registry/actions.json`, owned `root:root`, mode `0644`; A and B may read it, neither may write it.
- Requests carry an admitted action id, a bounded parameter object, the expected immutable identity of anything staged, and the approving operation record.
- `check` is read-only. `install` is the A family. `apply` is the B family.
- A request whose action is not in the registry, whose parameter schema does not match, whose digest does not match, or whose role/path/mount is not admitted is refused before any effect.
- Staged material is verified against its immutable identity and used from that identity, never from a mutable caller-owned path.
- Effects are recorded with the operation record and the effect class declared for the action.

## The two lists

Site-chosen names; `odh-manager` here means whatever account A is on that host.

**List A — installation, granted to A on every managed host:**

```
Defaults:odh-manager !requiretty
odh-manager ALL=(root) NOPASSWD: /usr/libexec/odh/hostctl check
odh-manager ALL=(root) NOPASSWD: /usr/libexec/odh/hostctl install
```

**List B — routine operation, granted to the non-root Agent:**

```
Defaults:odh-agent !requiretty
odh-agent ALL=(root) NOPASSWD: /usr/libexec/odh/hostctl check
odh-agent ALL=(root) NOPASSWD: /usr/libexec/odh/hostctl apply
```

Four exact entries, no wildcard, no argument matching, no shell. The Agent's block does not include `install`; the Manager's block does not include `apply` on hosts where the Agent is the routine owner, except where a declared change operation needs A, which is a separate approved operation rather than a widened list.

## What the Agent needs root for

Everything privileged goes through `apply`. This table is the answer to "what does the agent actually do with privileges".

| Action id | Family | Effect class | Fixed mapping | Runs as |
| --- | --- | --- | --- | --- |
| `host.packages` | install | package-state | `dnf` transaction from the approved closure in the signed bundle | root |
| `host.accounts` | install | identity | `getent`, `groupadd`, `useradd` for declared accounts; home only at creation | root |
| `host.directories` | install | local-state | `install -d` on a verified mount, fixed owner and mode | root |
| `host.payload` | install | artifact | digest verification, then extraction into `/opt/odh/bundles/<bundle-id>/` | root |
| `host.config` | install | configuration | `install -m` of role configuration into `/etc/odh/roles/<role-instance>/` | root |
| `host.units` | install | service-definition | write fixed unit files, `systemctl daemon-reload`, `enable` | root |
| `host.agent.start` | install | service-state | `systemctl start odh-agent.service` | root |
| `role.start` / `role.stop` / `role.restart` | apply | service-state | `systemctl <verb> odh-<role>.service` for an admitted role instance | root |
| `bundle.stage` | apply | artifact | digest verification into `/opt/odh/bundles/.staging/<bundle-id>/` | root |
| `bundle.activate` | apply | artifact + service-state | atomic switch of the admitted bundle pointer, then restart of dependent roles | root |
| `config.apply` | apply | configuration | typed configuration for an admitted role instance | root |
| `native.hdfs.ha` | apply | authority-moving | `hdfs haadmin -transitionToActive` / `-transitionToStandby` for an admitted nameservice | role account via its keytab |
| `native.hdfs.safemode` | apply | authoritative-state | `hdfs dfsadmin -safemode enter` / `leave` / `wait` | role account |
| `native.hdfs.saveNamespace` | apply | metadata-effect | `hdfs dfsadmin -saveNamespace` | role account |
| `native.hdfs.refreshNodes` | apply | membership | `hdfs dfsadmin -refreshNodes` | role account |
| `native.yarn.rm` | apply | authority-moving | `yarn rmadmin -transitionToActive` / `-transitionToStandby` / `-refreshQueues` | role account |
| `native.pg.switchover` | apply | authority-moving | Patroni local REST `POST /switchover` or `/failover` | no sudo; mutual TLS as the Agent |

Not privileged, so not on any list: `findmnt` and `df` mount and capacity probes, `systemctl show`, `journalctl` through `systemd-journal` group membership, Prometheus and health endpoint reads, Patroni REST reads, and hashing staged artifacts.

## Accounts and paths

Defaults for platform-packaged services. Native packages keep their own tested accounts and paths. The instance is scoped to its cluster and admitted service role, never inferred from a basename.

| Service roles | Default owner | Paths that must be declared and proved |
| --- | --- | --- |
| Manager, Agent | `odh-manager`, `odh-agent` | `/etc/odh`, `/var/lib/odh/manager`, `/var/lib/odh/agent`, separate protected key and trust stores, scoped sockets and logs |
| NameNode, ZKFC, JournalNode, DataNode, ZooKeeper voter | `odh-hdfs`, `odh-zookeeper` | name and edits directories, journal edits, each block volume, voter data and transaction log, per-role keytab and certificate |
| ResourceManager, NodeManager, Spark driver and executors | `odh-yarn` daemon; admitted workload account for actual execution | RM state, NodeManager local and spill directories, container logs, aggregation destination, matching client and node-local Spark runtime |
| Hive Metastore, Ranger Admin and sync role | `odh-hms`, `odh-ranger` | external database or schema ownership, protected client configuration, native audit and spool, bounded caches |
| Trino coordinator and workers | `odh-trino` | catalog and configuration, node data and spill mounts, native logs |
| Airflow API server, scheduler with LocalExecutor, DAG processor | `odh-airflow` | separate locked runtime, task and scheduler logs, approved DAG publication boundary, metadata SQL, submission identity |
| Managed PostgreSQL, Patroni, etcd, HAProxy | package-native `postgres`; etcd and HAProxy use their admitted identities | `PGDATA` and WAL placement, etcd member and recovery state, HAProxy configuration and key permissions |
| Platform-managed FreeIPA and OS components | package-native accounts, groups and units | native directory, KDC, CA and log locations |
| Prometheus, Alertmanager, Alloy, VictoriaLogs | `odh-prometheus`, `odh-alertmanager`, `odh-alloy`, `odh-victorialogs` | explicit TSDB, alert state, spool, retention and storage paths |

Layout defaults: immutable payload under `/opt/odh/bundles/<bundle-identity>/`, role configuration under `/etc/odh/roles/<role-instance-id>/`, persistent state under `/var/lib/odh/roles/<role-instance-id>/`, local logs under `/var/log/odh/roles/<role-instance-id>/` where the journal is not used. Root-owned executable and policy areas stay separate from daemon-writable state and from delivery repositories.

ODH-created accounts carry `/var/lib/<account>` as their home value, created only at account creation and only for a documented role requirement. A home is not the role's data directory. An admitted existing account is reused untouched; a missing required home is reported, never repaired. No global UID or GID numbers are prescribed.

## Host bootstrap checklist (acceptance environment provider)

Per guest, before any platform action:

1. Guest created from the admitted EL9 or EL8 image, at the admitted vCPU, memory and disk envelope, with a separate data disk.
2. Hostname set, static address assigned, forward and reverse DNS resolving from every guest — Kerberos preflight fails without reverse resolution.
3. Time synchronised from the declared source.
4. Acceptance account present with the agent operator's SSH public key and elevated rights.
5. Outbound network denied except the declared artifact ingress path.
6. The four `hostctl` entries above written into `sudoers` for A and B, and verified with `visudo -c`.

Nothing in this file grants rights by itself; it is the reviewed input to that checklist and to the `PRIV-A`, `PRIV-B` and `ACCT` cases.
