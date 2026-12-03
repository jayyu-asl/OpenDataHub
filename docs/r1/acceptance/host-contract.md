# Host contract: accounts, paths and the two privilege lists

What a managed host must look like, what the two privileged principals may do, and the exact commands a customer's administrator reviews before writing `visudo`. The product never edits `sudoers`.

## Principals

| Principal | Who it is | Scope |
| --- | --- | --- |
| **A** | The installation principal. The Manager runs as A on its own host; on every other host A executes the approved installation on the Manager's behalf over the verified SSH route | Installation and declared change: packages, accounts, directories, payloads, configuration, units, agent start |
| **B** | `odh-agent`, a non-root system account on every managed host | Routine role actions: service state and native administrative commands |
| **Role accounts** | Per-service non-login accounts, listed below | Own one service's processes, configuration and state |
| **Acceptance account** | A human or automation account with elevated rights, used only on the acceptance estate | Not a product model. The product's own least privilege is what `PRIV-A`, `PRIV-B` and `ACCT` test |

A and B are distinct host principals with independently scoped lists. A's list is never copied to B.

## Two lists, one file each, the same on every host

There is exactly **one List A and one List B** for the whole deployment. The same two files are installed on every managed host; `sudoers` is not generated per host and does not encode placement.

That works because the lists describe **what a principal may do to a role family**, never where the role runs:

- The host's own manifest decides which role instances exist there.
- `systemd` scopes service actions to units that are actually installed, so a `systemctl restart odh-namenode-*.service` entry on a compute-only host has nothing to act on.
- A native command needs the local configuration and the local Kerberos identity for that role. On a host that does not run the role, the command fails before it can act.
- A deployment-time **coverage check** verifies that every role in the manifest is covered by an entry in the shared list. A role that the list cannot cover fails deployment instead of prompting a wider list.

### Instance vocabulary

Control-plane identifiers are a fixed product vocabulary — `nn1`/`nn2`, `rm1`/`rm2`, `jn1`–`jn3`, `zk1`–`zk3`, `hms1`/`hms2`, `rng1`/`rng2`, `af-sch1`/`af-sch2` — so authority-moving commands can stay **literal** in the shared list even though placement is free. Families whose instance count varies with the shape — DataNode, NodeManager, Trino worker — use a family wildcard, because there is no bounded vocabulary to enumerate.

## Why the lists are literal

The reviewed artifact is the `sudoers` file itself, not a template and not a privileged wrapper. A customer security review has to read the actual native commands and be able to say what each one does. A single opaque helper would move that review inside a binary the customer cannot inspect, so there is no helper on either list.

```text
role manifest (families, instances, paths, packages, native actions)
  → the shared List A and List B, plus /etc/sudoers.d/odh-<principal>.md
    (the same entries, each with a one-line effect note)
```

Both files ship in the handoff packet, reviewable once and stable across hosts.

### Generation rules

1. One entry per command and argument vector. Wildcards are admitted only in the positions below; every other position is literal.
2. The run-as identity is written into the entry: `(root)` for service and file effects, the specific role account for a native command that must use its own Kerberos identity.
3. No `ALL` command token, no `sudo sh -c`, no `env`, no interpreter, no `find -exec`, and no caller-supplied executable path, run-as identity, destination root, keytab or principal.
4. File effects name a literal mode and owner; the only admitted source wildcard is a digest-verified bundle subtree, and the destination root is one of the admitted prefixes, never a caller-chosen path.
5. Package entries use the signed offline repository, not a package name chosen at runtime.
6. `check`-style probes need no entry: `findmnt`, `df`, `stat`, `systemctl show`, `journalctl` through group membership, REST reads and hashing are unprivileged.
7. The generated files are verified with `visudo -c` before handoff.

### Wildcard policy

Three admitted positions. Everything else literal.

| Id | Admitted pattern | Why the surrounding literals bound it |
| --- | --- | --- |
| W1 | `/usr/bin/systemctl <start\|stop\|restart> odh-<family>-*.service` for variable-count families only | The verb, path and family prefix are literal; `systemd` only acts on units present on that host, and fixed-vocabulary families are enumerated literally instead |
| W2 | `/usr/bin/install -m <mode> -o <owner> /opt/odh/bundles/<bundle-id>/<subtree>/* /etc/odh/roles/*/conf/` | Source is an immutable, digest-verified bundle subtree; the destination root, mode and owner are literal and only the role-instance leaf is wildcarded, so the wildcard cannot read outside the bundle or write outside the admitted root |
| W3 | `/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *` (A only) | The repository is the signed closed set; the residual risk is that a compromised A may install any package the closure contains, which repository signing and closure review own |

Forbidden wildcard positions: executable path, run-as identity, the destination root itself (`/etc/odh/`, `/var/lib/odh/`, `/var/log/odh/` and `/etc/systemd/system/` are always literal, and only the leaf below them may be wildcarded), the `systemctl` verb, authority-moving arguments (`hdfs haadmin -transitionToActive nn1` stays literal), keytab path, principal, and any `*` following `sh -c` or `env`.

`sudoers` matches the whole command line with `fnmatch`, where `*` also spans `/`. That is why a wildcard is admitted only where the literal text around it already fixes the path, the family or the repository.

## Which identity each effect needs

Root is only ever for host state and unit control. A native administrative command runs as the service account that owns the Kerberos identity, never as root.

| Effect | Identity in the entry | Why |
| --- | --- | --- |
| Start, stop or restart a data-plane or foundation role | `(root)` on List B | `systemd` unit control |
| Start, stop or restart a management role — Manager, management database, single-active authority | `(root)` on List A | Authority is single-active; the Agent never moves it |
| Package, account, directory, payload, configuration and unit installation | `(root)` on List A | Host installation |
| Native administrative command — `hdfs haadmin`, `hdfs dfsadmin`, `yarn rmadmin` | `(odh-hdfs)` or `(odh-yarn)` on List B | Needs that service's superuser principal, keytab and local configuration. Root has none of them |
| Patroni switchover or failover | no entry | The Agent calls the local Patroni REST interface with mutual TLS |
| Mount, capacity, unit-state and log probes | no entry | Unprivileged |

Why a service-account switch appears at all: the keytab is `0400` and owned by the service account, so `odh-agent` cannot use it directly. The alternative — giving the Agent its own administrative keytab — would widen who can act as a cluster superuser far beyond one reviewed `(odh-hdfs)` entry.

## List A — installation and declared change

Shared by every host, granted to A:

```
Defaults:odh-manager !requiretty
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/lib/odh/roles/*
odh-manager ALL=(root) NOPASSWD: /usr/sbin/groupadd --system odh-hdfs
odh-manager ALL=(root) NOPASSWD: /usr/sbin/useradd --system --no-create-home --gid odh-hdfs --shell /sbin/nologin odh-hdfs
odh-manager ALL=(root) NOPASSWD: /usr/bin/sha256sum --check /opt/odh/bundles/hadoop-3.5.0/SHA256SUMS
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/etc/* /etc/odh/roles/*/conf/
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/systemd/* /etc/systemd/system/
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl daemon-reload
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl enable odh-datanode-*.service
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-agent.service
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-manager.service
odh-manager ALL=(root) NOPASSWD: /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *
```

Account, directory, payload and unit entries are repeated once per family the product can deploy, not once per host.

## List B — routine operation

Shared by every host, granted to the non-root Agent:

```
Defaults:odh-agent !requiretty
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-datanode-*.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-datanode-*.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-datanode-*.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-namenode-nn1.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-namenode-nn2.service
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs haadmin -transitionToActive nn1
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs haadmin -transitionToStandby nn1
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs haadmin -transitionToActive nn2
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs haadmin -transitionToStandby nn2
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs dfsadmin -safemode enter
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs dfsadmin -safemode leave
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs dfsadmin -saveNamespace
odh-agent ALL=(odh-yarn) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/yarn rmadmin -transitionToActive rm1
odh-agent ALL=(odh-yarn) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/yarn rmadmin -transitionToStandby rm1
odh-agent ALL=(odh-yarn) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/yarn rmadmin -transitionToActive rm2
odh-agent ALL=(odh-yarn) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/yarn rmadmin -transitionToStandby rm2
odh-agent ALL=(odh-yarn) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/yarn rmadmin -refreshQueues
```

Where an action needs a Kerberos ticket, the corresponding `kinit` entry names the literal keytab and principal under the same role account. Managed PostgreSQL transitions do not appear at all: Patroni is driven through its local REST interface with mutual TLS as the Agent, which needs no privilege.

B's list never contains `dnf`, `useradd`, `groupadd`, `install`, `tar`, `systemctl enable`, `systemctl daemon-reload`, any write into `/etc/systemd/system`, `/etc/odh` or `/opt/odh/bundles`, or the unit of any management role — the Manager, its management database or anything else whose authority is single-active.

## Residual risk, stated

- The shared list grants a family on every host. On a host that does not run the family the entry is inert — no unit, no configuration, no principal — so the practical blast radius is the units present on that host. The coverage check and the manifest remain the record of intent, and management roles are absent from B by construction rather than by placement.
- The package entry trusts the approved offline repository and the signed closure, not the argv: a compromised A may install any package the signed repository contains.
- A literal administrative command can still move authority if B is compromised; that is why approval, fencing and audit live in the operation record, and `sudoers` is the last line of defence, not the first.
- A shared list cannot express an exception for one host. A shape that needs one gets its own reviewed addition to the list, not a per-host file.

### When a shape seems to need a per-host exception

A shared list cannot express one host's exception, and that is deliberate. Before adding an entry or reaching for a per-host file, the order is:

1. **Is the operating system already the bound?** Most "only this host" needs are inert elsewhere: the unit is absent, the local configuration is absent, or the role's Kerberos identity is absent, so the command fails before it can act. Examples: `hdfs haadmin -transitionToActive nn1`, `yarn rmadmin -refreshQueues`, `hdfs dfsadmin -refreshNodes`.
2. **Is the effect on the wrong list at all?** Co-location is the case that looks hardest: one host runs both a data role and the Manager. The answer is not to widen B or to split it into per-family principals. **Management roles are not on List B.** The Manager, its management database and anything whose authority is single-active are actuated by A inside an approved change operation; B carries data-plane and foundation roles only. On a co-located host the two lists then own separate units and neither becomes an exception.
3. **Is it customer operations rather than product privilege?** A vendor-mandated command that the customer allows on exactly one host belongs in a declared change window under A, or in the customer's own tooling, not in the shared list.
4. **Injection is never a privilege question.** Disk detach, network partition, snapshot revert and filesystem fill run as the acceptance account on the acceptance estate; they never enter List A or List B.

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
2. Hostname set, static address assigned, forward and reverse DNS resolving from every guest; Kerberos preflight fails without reverse resolution.
3. Time synchronised from the declared source.
4. Acceptance account present with the agent operator's SSH public key and elevated rights.
5. Outbound network denied except the declared artifact ingress path.
6. The shared A and B files installed into `/etc/sudoers.d/` on every host, verified with `visudo -c`, and the reviewed copy kept with its digest.

Nothing here grants rights by itself; it is the reviewed input to that checklist and to the `PRIV-A`, `PRIV-B` and `ACCT` cases.
