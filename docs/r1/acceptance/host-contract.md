# Host contract: accounts, paths and the two privilege lists

What a managed host must look like, what the two host accounts may do, and the exact commands a customer's administrator reviews before writing `visudo`. The product never edits `sudoers`.

## The two host accounts

| Account | Who it is | Scope |
| --- | --- | --- |
| **Manager** | `odh-manager`, the preparation account. The Manager runs as it on its own host; on every other host it prepares the host on the Manager's behalf over the verified SSH route | Host preparation and the management plane: the agent account and the package that makes a host managed, bootstrap staging and the placements it makes, role accounts, directories and homes, the management-plane units |
| **Agent** | `odh-agent`, a non-root system account on every managed host | Component installation, configuration and account creation: packages, payload, directories, configuration files, unit files and their enablement, the role accounts — and routine role actions: service state and native administrative commands |
| **Role accounts** | Per-service non-login accounts, listed below | Own one service's processes, configuration and state |
| **Acceptance account** | A human or automation account with elevated rights, used only on the acceptance estate | Not a product model. The product's own least privilege is what `PRIV-A`, `PRIV-B` and `ACCT` test |

The manager and the agent are distinct host accounts with independently scoped lists. The manager's list is never copied to the agent's ([ADR-0033](../../adr/0033-the-two-host-accounts-are-the-manager-and-the-agent.md)).

Which entry belongs in which list follows the division of labour: the manager prepares the host and controls the management plane; the agent installs and operates the component and runs the component's own declared commands as the role account. When a responsibility moves, its entries move with it and the reason is recorded. The two lists are not required to be disjoint by command text, and while a responsibility is being handed over they carry it on both.

## What moved, and why

Component installation is the Agent's work. [ADR-0036](../../adr/0036-the-agent-is-the-executor-and-admission-is-the-list.md) makes the Agent the executor: an adapter still issues literal argv, the Agent runs a command only when the agent list admits it, and the Manager renders, plans, records and audits. Installing a component is therefore an agent-list family: its OS packages from the signed offline repository, its payload files and unit files, its directories with their owner, group and mode, its configuration files at their declared literal destinations, its unit enablement and `daemon-reload`, and the role account that owns it — each derived from the Component Definitions through the role manifest, per instance where the definition declares instances, and refused when a definition names an account, unit or path the manifest does not declare.

The manager's list keeps every entry a manager-side runtime still executes, and nothing else. Host preparation is one of them: the agent account and its package, bootstrap staging and the placements, role accounts, directories and homes, and the enrollment unit's start. The management plane is the other: its directories and the enablement and control of its units. Delivery is not: it places packages, payload, unit files and unit enablement through the Agent ([#163](https://github.com/jayyu-asl/OpenDataHub/issues/163)), so no package, payload, unit-file, `daemon-reload` or `systemctl enable` entry for a role unit reaches the manager's list. Configuration placement moved the same way ([#164](https://github.com/jayyu-asl/OpenDataHub/issues/164)): the manager renders, plans, records and audits, and every command that touches the host file — create the staging directory, write the staged file, install it, read the effective digest back — is an entry on the agent's list that the Agent runs. A manager-dialed delivery or placement would be refused by the host rather than silently allowed.

Some entry texts are on both lists, and none of them is a handover. The role account, directory and home entries are shared because host preparation creates the account and the directory the component needs before an Agent exists on the host, and installing a component creates them where they are absent. The package entry is shared because host preparation installs the package that makes a host managed, while a delivery installs a component's packages. Delivery's other entries left the manager's list with [#163](https://github.com/jayyu-asl/OpenDataHub/issues/163), and configuration placement's have left it with [#164](https://github.com/jayyu-asl/OpenDataHub/issues/164). When the onboarding spec removes the Manager's key for good, the role-account entries leave it too. The agent list keeps them.

A component's own command is not a handover but a boundary: a native action's readback is a **run-as entry** on the agent's list, rendered `ALL=(<role account>)`, and the drain's stop is the declared role unit's own `systemctl stop` on that same list. No manager-side runtime ever ran either, so they appear on one list only.

## Two lists, one file each, the same on every host

There is exactly **one manager's list and one agent's list** for the whole deployment. The same two files are installed on every managed host; `sudoers` is not generated per host and does not encode placement.

That works because the lists describe **what an account may do to a role family**, never where the role runs:

- The host's own manifest decides which role instances exist there.
- `systemd` scopes service actions to units that are actually installed, so a `systemctl restart odh-namenode-*.service` entry on a compute-only host has nothing to act on.
- A role actuator unit exists only where the role exists, and it needs that role's keytab and local configuration. On a host that does not run the role, the unit is absent and the restart fails before it can act.
- A deployment-time **coverage check** verifies that every role in the manifest is covered by an entry in the shared list. A role that the list cannot cover fails deployment instead of prompting a wider list.

### Instance vocabulary

Control-plane identifiers are a fixed product vocabulary — `nn1`/`nn2`, `rm1`/`rm2`, `jn1`–`jn3`, `zk1`–`zk3`, `hms1`/`hms2`, `rng1`/`rng2`, `af-sch1`/`af-sch2` — so every unit and actuator instance can stay **literal** in the shared list even though placement is free. Families whose instance count varies with the shape — DataNode, NodeManager, Trino worker — use a family wildcard, because there is no bounded vocabulary to enumerate.

## What the two Go processes actually do

Manager (the manager account on its host):

- Serves the API, UI and RBAC, holds the durable operation records and the approval/fencing rules in the management database, and dispatches typed requests to Agents over mutual TLS.
- Prepares a host by connecting to it as the manager account over the verified SSH route: the agent account, bootstrap staging and the placements, the role accounts, directories and homes.
- Runs no delivery step: a delivery's packages, payload, unit files and unit enablement are placed through the Agent ([#163](https://github.com/jayyu-asl/OpenDataHub/issues/163)), and the entries that operation executes are the agent's.
- Places no configuration. A configuration change is rendered, planned and recorded here, and every command that writes or reads a host file is dispatched to the Agent as a command operation.
- Controls management-role units on its own host.

Agent (the agent account, non-root):

- Receives typed requests, installs and configures the components of the roles a host carries — packages from the signed offline repository, payload and unit files, directories, configuration files, unit enablement — creates a role account when it is absent, changes the state of data-plane and foundation role units, runs the admitted role actuator units, and reports results and observations.
- Places configuration on the host: it creates the staging directory under its own account, writes the rendered file into it, installs that file to its declared literal destination, and reads the digest of the installed file back, one command per file and no wildcard in any of them.
- Runs a native action's readback as the role account its entry names, never as itself and never with a wrapper the adapter composed, and stops a drained role instance through the declared unit's own control on its own list.
- Never chooses a component binary: the only component executables it may run are the entries that name them, and it never holds a component principal.

Neither process becomes a component. A component runs as its own account because its unit says so.

## Observation and collection

The Agent needs no privilege to answer "what is happening".

| What | How | Privilege |
| --- | --- | --- |
| Unit state | `systemctl show` and unit properties | none |
| Component health | The component's own HTTP endpoint on localhost, in its own protocol | network only |
| Metrics | Prometheus scrapes the components; the Agent queries the Prometheus HTTP API | none |
| Logs | Alloy ships files and journals to VictoriaLogs; the Agent queries VictoriaLogs | none |
| Configuration drift | The manager compares against recorded digests during change and verification; world-readable configuration can be hashed unprivileged | none for the Agent |
| Journals read directly, if ever | `systemd-journal` group membership | group, not `sudo` |

Explicitly out of reach for the Agent: component log files outside the journal, keytabs, data directories, and any component principal. If a diagnostic needs one of those, it is a declared change under the manager account or an operator action, not an Agent capability.

## Why the lists are literal

The reviewed artifact is the `sudoers` file itself, not a template and not a privileged wrapper, together with the actuator unit files it may start. A customer security review has to read the real command and be able to say what it does. A single opaque helper would move that review inside a binary the customer cannot inspect, so there is no helper on either list.

```text
role manifest (families, instances, paths, packages, native actions)
  → the shared manager's and agent's lists, plus /etc/sudoers.d/odh-<account>.md
    (the same entries, each with a one-line effect note)
```

Both files ship in the handoff packet, reviewable once and stable across hosts.

### Generation rules

1. One entry per command and argument vector. Wildcards are admitted only in the positions below; every other position is literal.
2. An entry runs as `(root)` unless it is the component's own command. A native action's readback is the run-as entry: it names the role account its declaration carries, the rendered line carries it as its run-as target, and its effect note says which account runs it and why. Everything else is a host installation effect or `systemctl` unit control — the drain's stop among them, because it stops the declared role unit — and a component's identity for those comes from its unit's `User=`, never from a sudoers run-as clause.
3. No `ALL` command token, no `sudo sh -c`, no `env`, no interpreter, no `find -exec`, and no caller-supplied executable path, destination root, keytab or account.
4. File effects name a literal mode and owner; the only admitted source wildcard is a digest-verified bundle subtree, and the destination root is one of the admitted prefixes, never a caller-chosen path.
5. Package entries use the signed offline repository, not a package name chosen at runtime.
6. `check`-style probes need no entry: `findmnt`, `df`, `stat`, `systemctl show`, `journalctl` through group membership, REST reads and hashing are unprivileged.
7. The generated files are verified with `visudo -c` before handoff.
8. A run-as entry's executable is one literal path inside a digest-verified bundle, and its arguments are the ones the declaration names. The adapter that issues it composes them from the same declaration and names no account: it issues the argv, the entry supplies the run-as.

### Admission and the versioned bundle directory

The emitted line pins the exact versioned bundle directory — `<payload root>/<bundle directory>/<executable> <arguments>` — because review must read the real command. The Agent's admission is derived from the same declarations, and matches the declared shape rather than one directory name: the payload root the role manifest declares, one literal directory beneath it, the declared executable, exactly its arguments, run as the account the declaration names. The reviewed line stays the statement of what can execute, and the operating system is what enforces the line: a command whose bundle directory the emitted line does not pin is refused by `sudo`, recorded as `policy_refused` naming the command and the list, and never retried. There is no wildcard in an executable path and none in a component binary, on either list.

### Wildcard policy

Three admitted positions. Everything else literal.

| Id | Admitted pattern | Why the surrounding literals bound it |
| --- | --- | --- |
| W1 | `/usr/bin/systemctl <start\|stop\|restart> odh-<family>-*.service` for variable-count families only | The verb, path and family prefix are literal; `systemd` only acts on units present on that host, and fixed-vocabulary families are enumerated literally instead |
| W2 | `/usr/bin/install -m <mode> /opt/odh/bundles/<bundle-id>/<subtree>/* /etc/<artifact>/<role>/conf/` (the agent's list only) | The wildcard is source-only: it names the files of an immutable, digest-verified bundle subtree, and the destination and mode are literal. Ownership is the root the entry already runs as: the entry carries no `-o` or `-g`, so `install` keeps the owner of the privileged invocation, and the wildcard cannot write outside the bundle or write anywhere but the one declared configuration directory. The digest check that backs it is the Manager's own: the delivery lists the placed tree and hashes it through the Agent as unprivileged probes, reproduces its content digest and refuses a mismatch before any payload entry runs, so the list carries no per-bundle `sha256sum --check` entry (ADR-0023) |
| W3 | `/usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *` (both lists: the agent's for a delivery, the manager's for the package that makes a host managed) | The repository is the signed closed set; the residual risk is that a compromised agent or manager account may install any package the closure contains, which repository signing and closure review own |

Every directory the platform creates is literal, so a wildcard is never admitted in a destination. Forbidden wildcard positions: the executable path, any destination — a configuration directory, a log directory, a home or `/etc/systemd/system/`, all of which the role manifest renders to one literal path — the `systemctl` verb, any component binary (`hdfs`, `yarn`, `kinit`, `patronictl`) in a list, keytab path, account, and any `*` following `sh -c` or `env`.

`sudoers` matches the whole command line with `fnmatch`, where `*` also spans `/`. That is why a wildcard is admitted only where the literal text around it already fixes the path, the family or the repository.

## Which identity each effect needs

The two lists belong to two accounts: the manager prepares the host and controls management roles, the agent installs and operates the data-plane and foundation roles. Neither ever becomes a component's identity. A role runs as its own account because its unit says so, not because the Agent is allowed to act as it.

| Effect | Privilege surface | Why |
| --- | --- | --- |
| Start, stop or restart a data-plane or foundation role | `systemctl` entry on the agent's list | The unit already declares its own `User=`; the Agent only changes unit state |
| Start, stop or restart a management role — Manager, management database, single-active authority | `systemctl` entry on the manager's list | Authority is single-active; the Agent never moves it |
| Package, account, directory, payload, configuration and unit installation | Literal entries on the agent's list | Component installation is the Agent's work ([ADR-0036](../../adr/0036-the-agent-is-the-executor-and-admission-is-the-list.md)); the manager's list keeps a copy only while a manager-side runtime still executes it — host preparation, and the offline install until [#163](https://github.com/jayyu-asl/OpenDataHub/issues/163). Configuration placement keeps no copy: the manager places nothing on the host itself |
| Native administrative action — the actuation: planned NameNode or ResourceManager transition, safe-mode change, namespace save | **No sudo entry of its own.** The agent's list carries `systemctl start` and `stop` on the role's actuator unit, and the unit runs the literal command as the role's own account | The action needs that service's superuser principal, keytab and local configuration; root has none of them, and the Agent is not that account |
| Native action readback | A **run-as entry** on the agent's list: the component's own executable inside its bundle, with the declared arguments, rendered `ALL=(<role account>)` | The answer must be the component's own, so the entry names the account and the Agent runs it that way. The adapter issues the literal argv and names no account |
| The drain's withdrawal of a role instance | The `systemctl stop` unit-control entry the agent's list already carries for that role's unit | The instance is stopped by the control its own unit answers to, so it stops as the account the unit declares; the declared `start-foreground` never writes the pid file a control script's `stop` reads |
| Running a component's own executable any other way | No entry | The only component executable on either list is the native action's readback, run as the role account |
| Reading unit state, health, metrics, logs and world-readable configuration | No entry | Unprivileged; see the collection table above |
| Patroni switchover or failover | No entry | The Agent calls the local Patroni REST interface with mutual TLS |
| Mount, capacity, unit-state and log probes | No entry | Unprivileged |

### Role actuators

An action that must run with a component's identity is packaged as an **actuator unit**, for example `odh-hdfs-actuator@nn1.service` with a literal `ExecStart=/opt/odh/bundles/hadoop-3.5.0/bin/hdfs haadmin -transitionToActive nn1` and `User=odh-hdfs`.

- The unit file ships inside the signed bundle and is reviewed with it; the handoff packet lists one `ExecStart` line per actuator.
- The Agent may only start or stop the unit. It passes no argument, selects no name and supplies no path, so the actuator's command cannot vary at runtime.
- The readback that proves the effect is declared beside its actuator, in the same definition: the actuator's own executable with the arguments that report what the effect left behind. It runs as the role account through the agent's list entry, the adapter issues the literal argv, and the action's evidence is that answer rather than the actuator's exit status.
- The same approval, fencing and audit rules apply as for any operation: the actuator is started as the effect of an approved record, and its exit status is evidence, not an outcome.
- `kinit` needs no entry either: the actuator unit runs as the role account and uses that account's keytab and private credential cache.

## What management actually consists of

Component management is three surfaces, and native commands are the smallest of them.

1. **Declared configuration** is the main surface. ODH generates, validates and writes each role's configuration into that role's literal configuration directory, `/etc/<artifact>/<role>/conf/`, detects drift, and restarts to make a change effective. Configuration groups, role overrides, pre- and post-change validation all live here; start and stop are how configuration becomes effective, not what management is.
2. **Unit lifecycle** covers install, enable, start, stop, restart, version replacement and retirement. Component installation is the Agent's — it installs the file, enables the unit and starts the service; the Manager keeps the management plane's own units.
3. **Native administrative actions** exist only where a component's own API or SQL cannot express the operation, and each is an admitted actuator unit with a literal command, shipped and reviewed with its bundle, or a component's own REST or RPC interface.

R1's complete native action set:

| Component | Action | Entry point | Identity |
| --- | --- | --- | --- |
| HDFS NameNode | planned transition between `nn1` and `nn2` | actuator unit | `odh-hdfs` |
| HDFS | safe-mode enter or leave, `saveNamespace` | actuator unit | `odh-hdfs` |
| HDFS DataNode | decommission or recommission | exclude file written by the manager, then `refreshNodes` actuator | `odh-hdfs` |
| YARN ResourceManager | planned transition, `refreshQueues` | actuator unit | `odh-yarn` |
| YARN | queue definition change | configuration written by the manager, then `refreshQueues` | `odh-yarn` |
| Hive Metastore | schema initialisation or upgrade | actuator unit | `odh-hms` |
| Ranger | policy create, update, delete | Ranger Admin REST as the platform principal | network, no shell |
| Trino | catalog or configuration change | configuration by the manager, restart by the agent | none |
| Airflow | DAG publication and configuration | file placement by the manager, restart by the agent | none |
| Patroni | switchover or failover | local REST with mutual TLS | the Agent itself |
| FreeIPA | user, group and service principal | IPA JSON-RPC as the admin principal | network, no shell |
| FreeIPA | keytab issuance for a role | actuator unit on the target host | that role's account |

A fourth surface touches no component at all and is still management: approval, fencing, audit, evidence and the queries against Prometheus and VictoriaLogs.

The product's value is generated and validated configuration, operation records, fencing and evidence — not a per-component command repertoire. Where a native command is unavoidable it becomes an enumerable actuator rather than a general shell, which is also why the PRD refuses to clone Cloudera Manager.

## The manager's list — host preparation and the management plane

Shared by every host, granted to the manager account. It carries what host preparation executes and the management plane, and nothing a delivery executes:

```
Defaults:odh-manager !requiretty
odh-manager ALL=(root) NOPASSWD: /usr/sbin/groupadd --system odh-hdfs
odh-manager ALL=(root) NOPASSWD: /usr/sbin/useradd --system --no-create-home --gid odh-hdfs --home-dir /var/lib/odh-hdfs --shell /sbin/nologin odh-hdfs
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/namenode/conf
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/journalnode/conf
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/datanode/conf
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/log/odh-hdfs
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/lib/odh-hdfs
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/odh-manager/conf
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/odh-manager/ca
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/odh-agent/conf
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/odh-agent/ca
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl enable odh-manager.service
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-manager.service
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-manager.service
odh-manager ALL=(root) NOPASSWD: /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *
odh-manager ALL=(root) NOPASSWD: /usr/sbin/groupadd --system odh-agent
odh-manager ALL=(root) NOPASSWD: /usr/sbin/useradd --system --no-create-home --gid odh-agent --home-dir /var/lib/odh-agent --shell /sbin/nologin odh-agent
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -d -m 0700 -o odh-manager -g odh-manager /var/lib/odh-manager/bootstrap
odh-manager ALL=(root) NOPASSWD: /usr/bin/install -m 0640 -o odh-agent -g odh-agent /var/lib/odh-manager/bootstrap/agent.yaml /etc/odh-agent/conf/odh-agent.yaml
odh-manager ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-agent-enroll.service
```

Account and directory entries are repeated once per role and per family the product can deploy, not once per host; the payload install, the unit-file install, `daemon-reload` and the role units' `systemctl enable` are not on this list at all. `contracts/privilege/golden/etc/sudoers.d/odh-manager` is the complete emitted list; `contracts/privilege/golden/etc/sudoers.d/odh-agent` is the other, and the two are compared as files so the change to what either account may do is a diff.

The entries the manager keeps and the reason each stays:

| Family | Why it is still on the manager's list |
| --- | --- |
| The agent account, bootstrap staging, the placements, the enrollment unit start | Host preparation is the manager's: it places the agent's configuration, trust anchor, role manifest and enrollment token, and starts the unit that enrolls the host. The bootstrap staging directory stays the manager's because host preparation writes the placement sources there |
| Role accounts, directories, homes | Host preparation creates them over the verified SSH route, before an Agent exists on the host; the agent's list carries the same text, because creating the account where it is absent is part of installing the component |
| The package entry | Host preparation installs the package that makes a host managed with it, as the manager, before the Agent exists. The agent's list carries the same text for the component packages a delivery installs |
| Payload, unit files, `daemon-reload`, a role unit's `systemctl enable` | Gone with [#163](https://github.com/jayyu-asl/OpenDataHub/issues/163): delivery places the payload, the unit files and the enablement through the Agent. Nothing manager-side executes them, so they are on the agent's list only |
| Configuration-file installs | Gone with [#164](https://github.com/jayyu-asl/OpenDataHub/issues/164): configuration placement runs on the host by the Agent. The staging write, the staging directory and the install entry are on the agent's list only |
| Management-plane directories and units | The manager places, enables and controls the management plane; the agent never moves it |

## The agent's list — installation, configuration and routine operation

Shared by every host, granted to the non-root agent account. It carries the component installation of every role family the deployment can place, the native action's readback run as the role account, and the routine operation of the role units:

```
Defaults:odh-agent !requiretty
odh-agent ALL=(root) NOPASSWD: /usr/sbin/groupadd --system odh-hdfs
odh-agent ALL=(root) NOPASSWD: /usr/sbin/useradd --system --no-create-home --gid odh-hdfs --home-dir /var/lib/odh-hdfs --shell /sbin/nologin odh-hdfs
odh-agent ALL=(root) NOPASSWD: /usr/bin/install -d -m 0755 -o root -g root /etc/hadoop/datanode/conf
odh-agent ALL=(root) NOPASSWD: /usr/bin/install -d -m 0750 -o odh-hdfs -g odh-hdfs /var/log/odh-hdfs
odh-agent ALL=(root) NOPASSWD: /usr/bin/install -d -m 0700 -o odh-agent -g odh-agent /var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf
odh-agent ALL=(root) NOPASSWD: /usr/bin/tee /var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf/zoo.cfg
odh-agent ALL=(root) NOPASSWD: /usr/bin/install -m 0644 -o root -g root /var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf/zoo.cfg /etc/zookeeper/zookeeper-voter/conf/zoo.cfg
odh-agent ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/etc/* /etc/hadoop/datanode/conf/
odh-agent ALL=(root) NOPASSWD: /usr/bin/install -m 0644 /opt/odh/bundles/hadoop-3.5.0/systemd/* /etc/systemd/system/
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl daemon-reload
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl enable odh-datanode-*.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/dnf -y --disablerepo=* --enablerepo=odh-offline install *
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-datanode-*.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-datanode-*.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-datanode-*.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-namenode-nn1.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl restart odh-namenode-nn2.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl start odh-hdfs-actuator-namenode-transition-to-active@nn1.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-hdfs-actuator-namenode-transition-to-active@nn1.service
odh-agent ALL=(root) NOPASSWD: /usr/bin/systemctl stop odh-zookeeper-voter-zk1.service
odh-agent ALL=(odh-zookeeper) NOPASSWD: /opt/odh/bundles/zookeeper-3.10.0/bin/zkCli.sh -server 127.0.0.1\:2181 listquota /zookeeper
```

One run-as entry is the component's own command: the readback is the declared actuator's executable with the arguments that report what the effect left behind. It names the role account its declaration carries, so the command runs inside that account's permissions and not as root. The drain's stop is unit control rather than a component command: it is the `systemctl stop` the agent's list already carries for that role's unit, so the instance stops as the account its unit declares. The adapter names no account and issues the literal argv; the list supplies the privilege. `contracts/privilege/golden/etc/sudoers.d/odh-agent` is the complete emitted list, and its companion `.md` states, per entry, which account runs it and why.

The agent's list carries `dnf`, `groupadd`, `useradd`, `install`, `tee`, `systemctl enable` and `systemctl daemon-reload` because component installation and configuration placement are its work; what it never carries is the management plane — the manager's and agent's own units, the management directories, the enrollment the manager performs — or a `restart` of an actuator unit. `tee` appears once per declared configuration file and only with that file's literal staging path as its operand, so a staging write creates that one file and nothing else.

There is no general component repertoire on this list: no `hdfs`, `yarn`, `kinit`, `patronictl` or arbitrary component binary, and no `zkCli.sh setquota`. Everything a component does under its own identity runs inside an actuator unit or through one declared run-as entry, as its own account, and no entry names a keytab or a certificate. The one run-as entry names a bundle executable and the declared configuration directory as arguments; it writes nothing and reaches no directory the role manifest does not declare.

### Where a rendered configuration file waits

A configuration change is staged under the **agent's** own staging root, `/var/lib/odh-agent/configuration/<family>/<role>/<declared path>`, and installed from there to the file's declared literal destination. The staging root belongs to the agent account, inside the directory the role manifest already declares as its home, and each staged parent directory is created by the agent's own `install -d` entry — so placing a configuration file needs no manager account, no path only the manager can write, and no wildcard. The bootstrap staging directory under `/var/lib/odh-manager/bootstrap` stays the manager's, because host preparation writes the agent's own placement sources there; the two staging trees are separate so that neither account needs the other's.

## Discovering what is missing

The shipped lists are a declared **starter set**, not a claim of completeness. Two mechanisms keep the gap visible and cheap to close, and neither of them widens a list on its own.

**Preflight.** The Agent can read its own effective privileges with `sudo -n -l` without running anything. The deployment therefore compares the host's actual list against the commands the manifest requires for the roles on that host, and reports every missing line before the first operation runs. A missing entry blocks the affected role and names the exact line to add.

**Runtime diagnosis.** If an operation is nevertheless refused, the result distinguishes three cases explicitly: not permitted by `sudoers`, permitted but the command failed, and permitted but the target state was wrong. A permission refusal names the operation record, the literal command and the missing list, leaves no partial effect, and is never retried automatically. The operation record keeps the refusal so the gap can be closed by a reviewed change.

Close the gap means changing the shared list through review — never the Agent editing `sudoers`, and never a runtime widening.

## Residual risk, stated

- The shared list grants a family on every host. On a host that does not run the family the entry is inert — no unit, no configuration, no account — so the practical blast radius is the units present on that host. The coverage check and the manifest remain the record of intent, and management roles are absent from the agent's list by construction rather than by placement.
- The package entry trusts the approved offline repository and the signed closure, not the argv: a compromised account that holds it may install any package the signed repository contains. Both host accounts hold it — the Agent for a delivery, the manager for the package that makes a host managed — and the closure and its signature are what bound each.
- The agent's list now carries installation, so a compromised agent account can install a component, create the role account it owns and place its declared configuration. Every one of those entries is literal — one destination, one mode, one owner — and the run-as clause keeps them root only because the effect is a host installation. What bounds them is the same thing that bounded the manager's copy: the declared destinations, the signed closure and the reviewed list.
- Starting an actuator, withdrawing an instance with the role's own control script, and reading a native action back are, in effect, acting with the role's identity for one fixed command each. That is the admitted boundary: each command is literal, shipped with the bundle, reviewed with it, and cannot be parameterised by the Agent. Approval, fencing and audit stay in the operation record.
- A shared list cannot express an exception for one host. A shape that needs one gets its own reviewed addition to the list, not a per-host file.

### When a shape seems to need a per-host exception

A shared list cannot express one host's exception, and that is deliberate. Before adding an entry or reaching for a per-host file, the order is:

1. **Is the operating system already the bound?** Most "only this host" needs are inert elsewhere: the unit is absent, the local configuration is absent, or the role's Kerberos identity is absent, so the command fails before it can act. Examples: `hdfs haadmin -transitionToActive nn1`, `yarn rmadmin -refreshQueues`, `hdfs dfsadmin -refreshNodes`.
2. **Is the effect on the wrong list at all?** Co-location is the case that looks hardest: one host runs both a data role and the Manager. The answer is not to widen the agent's list or to split it into per-family accounts. **Management roles are not on the agent's list.** The Manager, its management database and anything whose authority is single-active are actuated by the manager inside an approved change operation; the agent carries data-plane and foundation roles only. On a co-located host the two lists then own separate units and neither becomes an exception.
3. **Is it customer operations rather than product privilege?** A vendor-mandated command that the customer allows on exactly one host belongs in a declared change window under the manager account, or in the customer's own tooling, not in the shared list.
4. **Injection is never a privilege question.** Disk detach, network partition, snapshot revert and filesystem fill run as the acceptance account on the acceptance estate; they never enter the manager's or the agent's lists.

## Accounts and paths

Defaults for platform-packaged services. Native packages keep their own tested accounts and paths. The instance is scoped to its cluster and admitted service role, never inferred from a basename.

| Service roles | Default owner | Paths that must be declared and proved |
| --- | --- | --- |
| Manager, Agent | `odh-manager`, `odh-agent` | `/etc/odh-manager/conf`, `/etc/odh-manager/ca`, `/etc/odh-agent/conf`, `/etc/odh-agent/ca`, `/var/lib/odh-agent`, `/var/log/odh-manager`, `/var/log/odh-agent`, separate protected key and trust stores, scoped sockets |
| NameNode, ZKFC, JournalNode, DataNode, ZooKeeper voter | `odh-hdfs`, `odh-zookeeper` | name and edits directories, journal edits, each block volume, voter data and transaction log, per-role keytab and certificate |
| ResourceManager, NodeManager, Spark driver and executors | `odh-yarn` daemon; admitted workload account for actual execution | RM state, NodeManager local and spill directories, container logs, aggregation destination, matching client and node-local Spark runtime |
| Hive Metastore, Ranger Admin and sync role | `odh-hms`, `odh-ranger` | external database or schema ownership, protected client configuration, native audit and spool, bounded caches |
| Trino coordinator and workers | `odh-trino` | catalog and configuration, node data and spill mounts, native logs |
| Airflow API server, scheduler with LocalExecutor, DAG processor | `odh-airflow` | separate locked runtime, task and scheduler logs, approved DAG publication boundary, metadata SQL, submission identity |
| Managed PostgreSQL, Patroni, etcd, HAProxy | package-native `postgres`; etcd and HAProxy use their admitted identities | `PGDATA` and WAL placement, etcd member and recovery state, HAProxy configuration and key permissions |
| Platform-managed FreeIPA and OS components | package-native accounts, groups and units | native directory, KDC, CA and log locations |
| Prometheus, Alertmanager, Alloy, VictoriaLogs | `odh-prometheus`, `odh-alertmanager`, `odh-alloy`, `odh-victorialogs` | explicit TSDB, alert state, spool, retention and storage paths |

Layout defaults: immutable payload under `/opt/odh/bundles/<bundle-identity>/`; role configuration under `/etc/<artifact>/<role>/conf/` (0755, `root:root`); local logs under `/var/log/<account>/` (0750, the family account) where the journal is not used; homes under `/var/lib/<account>` only where the manifest declares `home_required`. The Manager and the Agent use `/etc/odh-manager/conf`, `/etc/odh-manager/ca`, `/var/log/odh-manager`, `/etc/odh-agent/conf`, `/etc/odh-agent/ca`, `/var/log/odh-agent`, and the Agent's own state, staging root (`/var/lib/odh-agent/configuration/`) and enrollment token live in `/var/lib/odh-agent`; the manager's bootstrap staging root is `/var/lib/odh-manager/bootstrap/`. Every one of those directories is literal: no directory the platform creates carries a wildcard, a cluster name or a role-instance id. Root-owned executable and policy areas stay separate from daemon-writable state and from delivery repositories.

The role-instance id stays an identity — it names the ledger row and the operation step — and appears in no path. A component's local persistent content is its home where the manifest requires one, otherwise an operator-confirmed data path. Nothing is created under a per-role state root, because the platform has no state to keep there.

ODH-created accounts carry `/var/lib/<account>` as their home value, created only at account creation and only for a documented role requirement. A home is not the role's data directory. An admitted existing account is reused untouched; a missing required home is reported, never repaired. No global UID or GID numbers are prescribed.

## Host bootstrap checklist (acceptance environment provider)

Per guest, before any platform action:

1. Guest created from the admitted EL9 or EL8 image, at the admitted vCPU, memory and disk envelope, with a separate data disk.
2. Hostname set, static address assigned, forward and reverse DNS resolving from every guest; Kerberos preflight fails without reverse resolution.
3. Time synchronised from the declared source.
4. Acceptance account present with the agent operator's SSH public key and elevated rights.
5. Outbound network denied except the declared artifact ingress path.
6. The shared manager and agent list files installed into `/etc/sudoers.d/` on every host, verified with `visudo -c`, and the reviewed copy kept with its digest.
7. On the host that runs the Manager, the `odh-manager` package installed from the signed offline repository. Its `systemd-sysusers` declaration, `/usr/lib/sysusers.d/odh-manager.conf`, is the one mechanism that creates `odh-manager`: `systemd-sysusers` creates the account and its matching group when the account is absent, with home `/var/lib/odh-manager` and shell `/sbin/nologin`, creates no home directory, and leaves an existing account untouched. On every other host the account, its SSH public key and the two lists are what the customer places; the verified SSH route never creates the manager account.

Nothing here grants rights by itself; it is the reviewed input to that checklist and to the `PRIV-A`, `PRIV-B` and `ACCT` cases.
