# Host contract: accounts, paths and the two privilege lists

What a managed host must look like, what the two privileged principals may do, and the exact commands a customer's administrator reviews before writing `visudo`. The product never edits `sudoers`.

## Principals

| Principal | Who it is | Scope |
| --- | --- | --- |
| **A** | The installation principal. The Manager runs as A on its own host; on every other host A executes the approved installation on the Manager's behalf over the verified SSH route | Installation and declared change: packages, accounts, directories, payloads, configuration, units, agent start |
| **B** | `odh-agent`, a non-root system account running the Agent service | Routine role actions: service state and native administrative commands |
| **Role accounts** | Per-service non-login accounts, listed below | Own one service's processes, configuration and state |
| **Acceptance account** | A human or automation account with elevated rights, used only on the acceptance estate | Not a product model. The product's own least privilege is what `PRIV-A`, `PRIV-B` and `ACCT` test |

A and B are distinct host principals with independently scoped lists. A's list is never copied to B, and no entry widens one into the other.

## Why the lists are literal

The reviewed artifact is **the generated `sudoers` file for that host**, not a template and not a privileged wrapper. A customer security review has to read the actual native commands, with their actual arguments, and be able to say what each one does. A single opaque helper would move that review inside a binary the customer cannot inspect, so there is no helper on either list.

The generator is deterministic and its input is the admitted role manifest:

```text
role manifest (roles, instances, paths, packages, native actions)
  → generated /etc/sudoers.d/odh-<host>   (reviewed, then installed by the customer)
  → generated /etc/sudoers.d/odh-<host>.md (same entries with a one-line effect note each)
```

Both files ship in the handoff packet. Re-running the generator on the same manifest produces the same file, byte for byte, and a manifest change produces a reviewable diff.

### Which host gets which instance

The generator runs **per host** against the admitted role manifest. The host carrying `namenode-nn1` gets entries naming `nn1`; the host carrying `namenode-nn2` gets `nn2`. Nothing is granted host-wide "just in case", and a host never carries an entry for an instance it does not run.

Placement is editable (`ODH-TOPO-003`), so a placement change is a manifest change: regenerate, review the diff, run `visudo -c`, then install. A file that no longer matches the manifest is a **detected drift**, not a silent widening. `PRIV-B` includes the drift check.

### Generation rules

1. One entry per command and argument vector. Wildcards are admitted only in the three positions listed below; every other position is a literal.
2. The run-as identity is written into the entry: `(root)` for service and file effects, the specific role account for a native command that must use its own Kerberos identity.
3. No `ALL` command token, no `sudo sh -c`, no `env`, no interpreter, no `find -exec`, and no caller-supplied executable path, run-as identity, destination path, keytab or principal.
4. File effects name a literal mode, owner and destination; the only admitted source wildcard is a digest-verified bundle subtree.
5. Package entries use the signed offline repository, not a package name chosen at runtime.
6. `check`-style probes need no entry: `findmnt`, `df`, `stat`, `systemctl show`, `journalctl` through group membership, REST reads and hashing are all unprivileged.
7. The generated file is verified with `visudo -c` and diffed against the manifest before handoff.

### Wildcard policy

Three admitted positions. Everything else literal.

| Id | Admitted pattern | Why the surrounding literals bound it |
| --- | --- | --- |
| W1 | `/usr/bin/systemctl <start\|stop\|restart> odh-<role-family>-*.service` | The verb, the path and the unit family are literal; the wildcard only covers the instance id, and a host carries one instance of that family in the admitted shapes |
| W2 | `/usr/bin/install -m <mode> -o <owner> /opt/odh/bundles/<bundle-id>/etc/* /etc/odh/roles/<role-instance>/conf/` | Source is an immutable, digest-verified bundle subtree; the destination directory, mode and owner are literal, so the wildcard cannot read or write outside the bundle and one role's configuration |
| W3 | `/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *` (A only) | The repository is the signed closed set; the residual risk is that a compromised A may install any package the closure contains, which the repository signing and closure review own |

Forbidden wildcard positions: executable path, run-as identity, destination path, the `systemctl` verb, authority-moving arguments (`hdfs haadmin -transitionToActive *`, `yarn rmadmin -transitionToActive *`), keytab path, principal, and any `*` following `sh -c` or `env`.

`sudoers` matches the whole command line with `fnmatch`, where `*` also spans `/`. That is exactly why a wildcard is admitted only where the literal text around it already fixes the path, the family or the repository, and why W1 keeps the verb and the unit prefix literal.

## List A — installation and declared change, granted to A

Generated per host from the roles it carries. Representative entries, with the literal values shown as `<literal>` where the generator has resolved them:

```
Defaults:odh-manager !requiretty
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/lib/odh/roles/namenode-nn1
odh-manager ALL=(root) NOPASSWD: /usr/sbin/groupadd --system odh-hdfs
odh-manager ALL=(root) NOPASSWD: /usr/sbin/useradd --system --no-create-home --gid odh-hdfs --shell /sbin/nologin odh-hdfs
odh-manager ALL=(root) NOPASSWD: /usr/bin/sha256sum --check /opt/odh/bundles/hadoop-3.5.0/SHA256SUMS
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/etc/core-site.xml /etc/odh/roles/namenode-nn1/conf/core-site.xml
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/systemd/odh-namenode-nn1.service /etc/systemd/system/odh-namenode-nn1.service
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl daemon-reload
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl enable odh-namenode-nn1.service
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-agent.service
odh-manager ALL=(root) NOPASSWD: /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install java-17-openjdk-headless
```

Every role on the host contributes its own directory, account, configuration, unit and package entries; the file therefore grows with the host's role list and stays readable.

## List B — routine operation, granted to the non-root Agent

Service state per role family under W1, with the verb and unit prefix literal:

```
Defaults:odh-agent !requiretty
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-namenode-*.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-namenode-*.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-namenode-*.service
```

A host that carries several families repeats the three lines per family. A host that carries a single instance may be generated with the literal unit name instead, and the generator records which form it chose.

Native administrative actions, one entry each, with the run-as identity that owns the Kerberos identity for that command:

```
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs haadmin -transitionToActive nn1
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs haadmin -transitionToStandby nn1
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs dfsadmin -safemode enter
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs dfsadmin -safemode leave
odh-agent ALL=(odh-hdfs) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/hdfs dfsadmin -saveNamespace
odh-agent ALL=(odh-yarn) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/yarn rmadmin -transitionToActive rm1
odh-agent ALL=(odh-yarn) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/yarn rmadmin -transitionToStandby rm1
odh-agent ALL=(odh-yarn) NOPASSWD: /opt/odh/bundles/hadoop-3.5.0/bin/yarn rmadmin -refreshQueues
```

Where an action needs a Kerberos ticket, the corresponding `kinit` entry is generated with the literal keytab path and the literal principal, under the same role account. Managed PostgreSQL transitions do not appear here at all: Patroni is driven through its local REST interface with mutual TLS as the Agent, which needs no privilege.

B's list never contains `dnf`, `useradd`, `groupadd`, `install`, `tar`, `systemctl enable`, `systemctl daemon-reload`, or any write into `/etc/systemd/system`, `/etc/odh` or `/opt/odh/bundles`.

## Residual risk, stated

- The package entries trust the approved offline repository and the signed closure, not the argv: a compromised A can install any package that the signed repo contains. Repo signing and closure review are the control.
- A literal administrative command can still move authority if B is compromised; that is why approval, fencing and audit live in the operation record, and why `sudoers` is only the last line of defence.
- W1 grants every instance of a family on that host. The admitted shapes carry one instance per family per host; a shape that carries two would widen the entry, so the generator refuses that combination instead of silently covering both.
- A generated file that is not regenerated after a manifest change drifts from the roles actually deployed. Handoff includes the diff check and a drift test in `PRIV-B`.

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
6. The generated A and B files installed into `/etc/sudoers.d/`, verified with `visudo -c`, and the reviewed copy kept with its manifest digest.

Nothing here grants rights by itself; it is the reviewed input to that checklist and to the `PRIV-A`, `PRIV-B` and `ACCT` cases.
