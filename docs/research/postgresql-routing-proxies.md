# PostgreSQL routing proxies and the VTGate question

**Research date:** 2026-11-30 (environment clock). **Ticket:** [Establish whether a VTGate-like PostgreSQL router can replace a DCS-based failover manager](https://github.com/jayyu-asl/OpenDataHub/issues/45). **Decision consumer:** the HA amendment of [Choose the Batch Lakehouse & HA artifact, runtime, and OS baseline](https://github.com/jayyu-asl/OpenDataHub/issues/24) and [Choose batch-path HA topology, resource budgets, and failure contracts](https://github.com/jayyu-asl/OpenDataHub/issues/27). No component is recommended here.

## Question and direct answer

The question is whether PostgreSQL has an equivalent of MySQL's VTGate — a router that hides backend topology and participates in failover — so that R1 can obtain availability without the DCS that Patroni needs.

**No.** There is no PostgreSQL component that does what VTGate does for MySQL, because VTGate does not do it for PostgreSQL at all. Vitess is documented as a MySQL/Percona Server clustering system, and its own PostgreSQL RFC is closed with the label *Won't Implement* [S2]; the current release line (v24.0, GA 2026-04-30) carries no PostgreSQL support [S1], [S5]. The "Vitess for Postgres" continuation, Multigres, is a separate project in early development whose architecture keeps an **etcd toposerver** and a separate failover orchestrator [S7], [S8] — it moves the coordination store, it does not remove it.

What the strongest candidate, Pgpool-II, adds over a plain primary-following proxy is: health-check-driven *detection*, quorum-gated *decision* across several Pgpool nodes, and detach/reject of the failed backend — but the *promotion* itself is still a user-supplied script (`failover_command`) that runs `pg_ctl promote` over SSH, and its own documentation says Pgpool-II "does not actually promote standby PostgreSQL" [S13], [S14]. Every other candidate either routes new connections only (PgBouncer, PgCat, Odyssey, HAProxy with `pgsql-check`) or re-points writes *after* something else has promoted a replica (PgDog, which states that it "doesn't replace tools like Patroni that actually orchestrate failovers") [S21].

So the choice the ticket poses is not "DCS versus no DCS". It is: **who decides that the old primary is gone, who is allowed to promote, and who stops the old primary from still answering** — and on all four questions the inspected PostgreSQL proxies either delegate to operator scripts (Pgpool-II), delegate to an external manager (PgDog, PgBouncer via DNS/`RECONNECT`), or answer only the routing half while a topology store answers the rest (Vitess, Multigres).

## Evidence boundary

**D** = documented: the cited source states it directly, and the quoted wording is on the page or file named. **L** = source interpretation: derived by combining two or more documented statements, none of which states the conclusion alone. **E** = researcher engineering inference, stated by no source.

Public primary sources only: vendor/upstream documentation, release pages, licence files, tagged sample scripts and upstream issue trackers, all retrieved 2026-11-30. **No deployment, no failover test, no benchmark, no configuration validation and no code reading beyond the files cited was performed.** Versions are the identifiers the sources print; they are research anchors, not an assembled support matrix. Documentation is not operational certification, and absence of a documented behaviour is recorded as missing evidence rather than as proof that the behaviour is absent.

The ticket names `docs/research/r1-cross-component-compatibility.md` as the format template; that file is not present in this worktree, so the section layout and the D/L/E marker convention above follow the ticket's own specification and the sibling assets in `docs/research/`.

## 1. Vitess / VTGate with PostgreSQL

| Claim | Evidence |
| --- | --- |
| Vitess is a MySQL-only system in current documentation | **D:** the v25.0 "What Is Vitess" page states Vitess "is an open-source database clustering system for horizontal scaling of MySQL" and "supports MySQL and Percona Server for MySQL"; VTGate is described as accepting **MySQL protocol** connections [S1] |
| PostgreSQL support was proposed and then refused, not shipped | **D:** vitessio/vitess issue #7084 "RFC: Postgres support" carries the label `Status: Won't Implement`; the maintainer comment of 2021-05-25 reads "The Vitess maintainer team currently has no plans to add Postgres support to Vitess… the best way to proceed would be to do it as a fork of Vitess" [S2]. The RFC's own scope shows why: VTGate "currently speaks the mysql protocol", the parser is MySQL, VReplication is "closely tied to MySQL's binlog replication", and "vtorc … currently uses a mix of vttablet and MySQL commands" [S2] |
| No PostgreSQL support in the release line | **D:** releases page lists v24.0.4 (2026-10-01) as current for the v24.0 line (GA 2026-04-30, EOL 2027-04-30), v23.0.7 (2026-10-01) for v23.0 (GA 2025-11-04); no PostgreSQL-related release, GA or otherwise, is listed [S5] |
| Vitess requires a topology service regardless of backend | **D:** the topology service "is a consistent data store (etcd, ZooKeeper, or Consul) that maintains the cluster state" and is listed as one of the three core components [S1] |
| Vitess's failover manager also requires that topology store | **D:** VTOrc is "the automated fault detection and repair tool of Vitess"; coordination among VTOrc instances and `vtctld` is done "by using the existing central topology-server. Each of these services, acquire a shard lock before it proceeds to run any fixes" [S3]. The binary takes `--topo-implementation`, `--topo-global-server-address`, `--topo-global-root`, and etcd/Consul/ZooKeeper lock settings [S4] |

**Interpretation (L).** "Vitess removes the DCS" is false in both directions. It requires a topology service before it can route anything, and it adds VTOrc as a second, independent actor whose only coordination primitive is a lock taken in that same topology service [S1], [S3], [S4]. Choosing Vitess for PostgreSQL would not be a choice at all — the PostgreSQL path does not exist upstream [S2].

**Interpretation (L).** Even the architecture's own division of labour is instructive for the ticket: in Vitess the router (VTGate) does **not** decide failover; a separate component decides, and the router learns the new primary from the topology store. A "VTGate for PostgreSQL" would therefore not answer the ticket's question about the DCS — it would need the same second opinion, which is exactly what Multigres reproduces.

## 2. The Vitess-for-Postgres lineage: Multigres

| Claim | Evidence |
| --- | --- |
| A separate project carries the "Vitess for Postgres" idea | **D:** Supabase's announcement of 2025-06-10 says Vitess is "a database clustering system for scaling MySQL (it doesn't work for Postgres)" and introduces Multigres as "a new proxy that sits in front of your Postgres database", Apache-2.0, by Vitess's co-creator [S6] |
| It is not production-ready | **D:** the repository README states "Multigres is a Vitess adaptation for Postgres. The project is currently in the early stages of development." [S8] |
| It keeps a coordination store | **D:** the architecture document is explicit: "we'll use etcd for the toposerver. Other similar tools like zookeeper or consul will not be supported", and describes global and local toposervers that "store runtime information for a Multigres cluster" [S7] |
| It keeps a separate failover decision-maker | **D:** "Multiorch's primary responsibility is to manage failovers"; the gateway "will smoothly redirect traffic to the new leader if there is a failover"; data flow step 5: "Multiorch watches the Multipoolers of each shard through their health streams and drives leader election and failover" [S7] |

**Interpretation (L).** Multigres is the closest thing to an answer to the ticket's framing, and its answer is: a router (Multigateway) plus a pooler (Multipooler) plus **etcd** plus an orchestrator (Multiorch). That is a larger moving-parts count than Patroni plus one DCS, not a smaller one — the DCS is renamed *toposerver* and retained.

**Not a candidate (vendor statement, V-level for this asset).** PlanetScale's managed PostgreSQL offering describes its sharding component Neki as "not a fork of Vitess", built alongside Vitess rather than as a Vitess PostgreSQL backend [S9]; the page does not describe a self-hostable component, so it does not bear on R1's self-hosted design.

## 3. Pgpool-II

### 3.1 Release and maintenance status

**D.** The project's front page carries the release notice of 2026-09-29: "Pgpool-II 4.7.3, 4.6.8, 4.5.13, 4.4.18 and 4.3.21 officially released", including seven security fixes in watchdog/heartbeat handling [S10]. Five release branches are therefore still receiving security releases on the research date. Pgpool-II 4.7.0 itself carries a release date of 2025-12-23 and major changes including removal of Slony mode, frontend/backend protocol 3.2 support and import of the PostgreSQL 18 SQL parser [S18].

**Licence (D).** `COPYING` is a permissive, BSD-style notice from the PgPool Global Development Group: "Permission to use, copy, modify, and distribute this software and its documentation for any purpose and without fee is hereby granted", with the usual no-endorsement and no-warranty clauses [S17].

### 3.2 Documented PostgreSQL version range

**D.** "Supported PostgreSQL server's versions are 7.4 and higher (some of the features may not work with older versions of PostgreSQL)"; all backends must run the same major version, and mixing build options is discouraged [S11]. **D.** The 4.7 configuration walk-through is written for **PostgreSQL 18.0** with Pgpool-II 4.7.0, and its RPM instructions install `pgpool-II-pg18-*` [S16]. **D.** 4.7.0 "Import PostgreSQL 18 new parser" [S18].

**Interpretation (L).** PostgreSQL 16 is inside the documented range and inside the version the current branch is exercised against in its own example, so the "does it cover 16" part of the ticket is answered yes. That is a documentation statement, not a certification.

### 3.3 What "automatic failover" actually is

**D.** Pgpool-II describes automatic failover as removing the broken server "from the server pool to continue the database task" [S11]. The mechanism is a **user command**: `failover_command` "specifies a user command to run when a PostgreSQL backend node gets detached", with placeholders for failed/new/old node identity (`%d %h %p %D %m %H %M %P %r %R %N %S`) [S12].

**D.** The shipped sample script shows where the promotion happens. `/etc/pgpool-II/sample_scripts/failover.sh` contains the comment `## Promote Standby node.` followed by an SSH call to the new node running `${PGHOME}/bin/pg_ctl -D ${NEW_MAIN_NODE_PGDATA} -w promote` [S13].

**D.** The PCP command documentation says the same thing from the operator side: `pcp_promote_node` "does not actually promote standby PostgreSQL backend unless switchover option is specified: it just changes the internal status of Pgpool-II and trigger failover and users have to promote standby PostgreSQL outside Pgpool-II" [S14].

**Interpretation (L).** Pgpool-II decides *when* and *which* node (health check plus, with watchdog, quorum), but it does not itself run the promotion. The promotion, and any fencing of the old primary, live in operator-written shell. That is a real difference from Patroni — Patroni issues `pg_ctl promote`/the PostgreSQL promote protocol itself and holds a leader lock — but it is not a difference that removes the need for a failover authority; it moves that authority into a script.

### 3.4 Watchdog, quorum and split brain

**D.** Watchdog exists to "coordinate multiple Pgpool-II, create a robust cluster system and avoid the single point of failure or split brain. To avoid the split brain, you need at least 3 Pgpool-II nodes." [S11]

**D.** The watchdog reference documents the decision machinery: `failover_when_quorum_exists` (default on; quorum = majority of live watchdog nodes), `failover_require_consensus` (default on; a minimum number of nodes must vote for the failover), `allow_multiple_failover_requests_from_node`, and `enable_consensus_with_half_votes` [S15]. The same page warns that half-votes "should aware that you take a risk to make split-brain happen" and gives a four-node two-network example in which both halves keep quorum [S15].

**D.** Quarantine semantics are documented and are exactly the split-brain boundary: when quorum is absent, the node that detected the backend failure "will quarantine the failed backend node until the quorum exists again"; "the quarantine operations does not executes the failover_command and silently detaches the problematic node, so in the case when the primary backend node is quarantined, the Pgpool-II will not promote the standby" [S15]. Separately, `detach_false_primary` uses `pg_stat_wal_receiver` to find a primary that no standby is connected to and detach it, and when watchdog is enabled that check is "solely by the judgment of the leader watchdog" with no majority consensus [S12].

**D.** Fencing of the *database* node is not part of the product. What the docs describe as self-fencing is the Pgpool node itself: if all interfaces in `wd_monitoring_interfaces_list` go down, "the watchdog will consider it as a complete network failure and the Pgpool-II node will commit the suicide" [S15]. Database-node fencing is a property of whatever the operator puts into `failover_command`.

**Interpretation (L).** Pgpool-II therefore has a genuine quorum layer — more than any other candidate here — but it is a quorum over *Pgpool nodes*, not over database nodes, and it produces a decision plus a script invocation. Whether a split leaves two writable primaries depends on the operator's script (e.g. STONITH, `pg_rewind`, VIP manipulation) and on `detach_false_primary`, not on Pgpool-II alone. This is the honest reading of "does it have a split-brain story": a detection-and-quarantine story, not a fencing guarantee.

### 3.5 What Pgpool-II needs beyond the database nodes

**D.** From the 4.7 configuration walk-through [S16]:

- Three Pgpool-II nodes (the example uses three, for watchdog), each with `pgpool_node_id`, `hostnameN`, `wd_portN`, `pgpool_portN`, heartbeat ports, plus a **virtual IP** moved with `if_up_cmd`/`if_down_cmd`/`arping_cmd` requiring sudo or setuid on `ip`/`arping`.
- **Passwordless SSH** from the Pgpool user to every database host: "To use the automated failover and online recovery of Pgpool-II, it is required to configure SSH public key authentication (passwordless SSH login) to all backend servers" [S16].
- A `pgpool_recovery` extension and PCP credentials (`.pcppass`, `pcp.conf`) for online recovery and `follow_primary_command`.
- Dedicated PostgreSQL roles for health check and replication-delay check, with `pg_monitor` membership, and `.pgpass` entries for the replication/superuser paths.

**Interpretation (L).** Pgpool-II adds a second cluster of stateful-ish nodes (the Pgpool tier), a floating VIP, cross-host SSH trust and database superuser credentials to the operator's script path. In a "must work disconnected, on customer VMs, with one management owner" product these are inventory items, not free.

## 4. PgCat, PgDog, Odyssey, PgBouncer and HAProxy with `pgsql-check`

### 4.1 Summary matrix

| Component | Version / licence on 2026-11-30 | What it does when the primary changes | Extra infrastructure |
| --- | --- | --- | --- |
| **Vitess / VTGate** | v24.0.4 (2026-10-01); Apache-2.0 [S5], [S1] | Not applicable to PostgreSQL: no PostgreSQL backend exists; RFC closed `Won't Implement` [S2]. For MySQL it routes to the primary recorded in the topology store, and VTOrc performs recovery under a topology lock [S1], [S3] | Topology service (etcd/ZooKeeper/Consul) + VTOrc + vtctld + vttablets [S1], [S3], [S4] |
| **Multigres** | early development; Apache-2.0 [S6], [S8] | Multigateway redirects traffic to the new leader; Multiorch "drives leader election and failover" [S7] | etcd global/local toposervers, Multipooler, pgctld, Multiorch, Multiadmin [S7] |
| **Pgpool-II** | 4.7.3 (2026-09-29), branches 4.7/4.6/4.5/4.4/4.3; BSD-style [S10], [S17] | Health check → quorum-gated detach → runs `failover_command`, whose sample promotes with `pg_ctl promote`; the daemon itself "does not actually promote" [S12], [S13], [S14] | ≥3 Pgpool nodes + VIP + passwordless SSH + `pgpool_recovery` + PCP auth [S16] |
| **PgCat** | v1.2.0 (2024-08-30), later releases are Helm-chart versions only; MIT [S19], [S20] | Reroutes around broken **replicas** via health checks; "The primary can never be banned" — no promotion, no primary re-selection [S19] | None beyond config; sharding is experimental except in the stable features listed [S19] |
| **PgDog** | v0.1.66 (19 Nov 2026, pre-1.0); AGPL-3.0 [S21], [S22], [S23] | "monitors Postgres replication state and can automatically redirect writes to a different database if a replica is promoted. This doesn't replace tools like Patroni that actually orchestrate failovers" [S21] | None; explicitly depends on an external orchestrator for the promotion itself [S21] |
| **Odyssey** | v1.5.3 and v1.6.0-rc1 published within weeks of the research date (release page prints 24 Nov and 5 Oct); BSD-3-Clause [S24], [S25], [S26] | `target_session_attrs` (since 1.4.1) selects a host per connection: `read-write`, `read-only`, `prefer-standby`, `any` [S24] | None; needs a multi-host `storage` block [S24] |
| **PgBouncer** | 1.26.1 (2026-10-14); ISC [S27], [S30] | Nothing: "PgBouncer does not have internal failover-host configuration nor detection"; the documented options are DNS reconfiguration, `RELOAD` with a new host, or `RECONNECT` [S28] | A separate routing/DNS mechanism [S28] |
| **HAProxy + `pgsql-check`** | 3.2.28 configuration manual; GPLv2 core with LGPL headers and an OpenSSL exception [S31], [S32] | Nothing beyond liveness: the check "sends a PostgreSQL StartupMessage and waits for either Authentication request or ErrorResponse message" — no query, no role test [S31] | An external check (e.g. an HTTP endpoint that runs `pg_is_in_recovery()`) to get primary-only routing — see 4.6 |

### 4.2 PgCat

**D.** The feature table marks "Failover — **Stable** — Queries are automatically rerouted around broken replicas, validated by regular health checks", and the failover section adds the decisive sentence for this ticket: "If the server is not reachable, it will be banned and cannot serve any more transactions for the duration of the ban… **The primary can never be banned.**" [S19]

**Interpretation (L).** PgCat's "failover" is replica evacuation. The primary entry is never removed, so if the primary dies, PgCat keeps trying to send primary traffic there; there is no promotion, no primary re-election and no fencing. Recovery requires the operator to make a new primary appear at the configured primary address (or reload config).

**D.** Licence is MIT ("released under the MIT license") [S19]. **D.** The last application release is `v1.2.0`, published 2024-08-30; the releases feed after that point contains `pgcat-0.2.1` … `pgcat-0.2.5`, which the release titles describe as "A Helm chart for PgCat" [S20]. **Interpretation (L):** at the research date there has been no new PgCat application release for more than two years, so "maintained" cannot be asserted from releases alone; commit-level activity was not measured.

### 4.3 PgDog

**D.** The README's failover section states the division of labour explicitly: PgDog "monitors Postgres replication state and can automatically redirect writes to a different database if a replica is promoted. This doesn't replace tools like Patroni that actually orchestrate failovers. You can use PgDog alongside Patroni (or AWS RDS or other managed Postgres host), to gracefully failover live traffic." Enabling it means setting every database `role = "auto"` and `lsn_check_delay` [S21].

**D.** Health checks remove unhealthy hosts "from the active rotation" and re-route queries [S21]. **D.** Licence is AGPL-3.0 [S22]; current release is `v0.1.66` dated 19 Nov (2026 by ordering), i.e. a pre-1.0 version scheme [S23].

**Interpretation (L).** PgDog answers only the routing half — and its own documentation says so. It is the clearest published statement among these candidates that the orchestrator is a separate concern.

### 4.4 Odyssey

**D.** "The target_session_attrs setting enables a pooler to direct client connections to PostgreSQL servers that meet specific role or session requirements", available "since 1.4.1", with values `read-write`, `read-only`, `prefer-standby` and `any`; it can be set on a listen port or a rule, and it requires several hosts in the `storage` block [S24].

**Interpretation (L).** Odyssey's primary-following is per-connection selection among configured hosts based on what the server reports. There is no promotion, no quorum, no health-based detach of the primary and no fencing in the inspected documentation.

**D.** Licence: BSD-3-Clause text, "Copyright (C) 2018 YANDEX LLC" [S25]. **D.** Releases `v1.5.3` and `1.6.0-rc1` appear at the top of the release feed; the page prints "24 Nov" and "05 Oct" without a year, so the exact years are not asserted here [S26].

### 4.5 PgBouncer

**D.** The FAQ answers the ticket's question in one line: "PgBouncer does not have internal failover-host configuration nor detection." The documented workarounds are DNS reconfiguration (`dns_max_ttl`, `dns_zone_check_period`), rewriting the host and `RELOAD`, or `RECONNECT` after "that other component has changed its connection routing information" [S28].

**D.** Features are pooling modes, low memory, online reconfiguration and online restart; no availability or topology feature is claimed [S29]. **D.** Current release 1.26.1 (2026-10-14) [S27]; ISC licence [S30].

**Interpretation (L).** PgBouncer is a pure pooler in this comparison: it neither detects nor follows a primary, and its contribution to R1's problem is limited to making endpoint changes cheap.

### 4.6 HAProxy with `pgsql-check`

**D.** The 3.2.28 configuration manual documents `option pgsql-check user <username>`: "This is the username which will be used when connecting to PostgreSQL server. The check sends a PostgreSQL StartupMessage and waits for either Authentication request or ErrorResponse message. It is a basic but useful test which does not produce error nor aborted connect on the server." [S31]

**Interpretation (L).** Because the check stops at the authentication/error boundary and issues no query, a hot standby passes it exactly as a primary does. `pgsql-check` on its own therefore cannot implement primary-following: it answers "is PostgreSQL answering", not "is this the primary". Getting primary-only routing requires an additional probe outside HAProxy — a well-known pattern (an HTTP endpoint or xinetd service that runs a role query such as `pg_is_in_recovery()` and feeds `option httpchk`) [S33, secondary]. That check, and its failure semantics, become another moving part the operator owns.

**D.** Licence: GPL version 2 for the program with LGPL for exportable include files, plus an OpenSSL linking exemption [S32].

**Interpretation (E).** HAProxy itself never promotes and has no PostgreSQL transaction awareness; it is a TCP stream forwarder. Anything about "in-flight transaction at promotion" is therefore a property of the backend connection breaking, not of HAProxy behaviour.

## 5. New connections only, or in-flight sessions too?

The ticket asks, for every candidate, three things: whether it routes new connections only, what happens to a transaction in progress at promotion, and whether the old primary is still reachable through it after a split.

| Candidate | New connections only? | Transaction in progress at promotion | Old primary reachable through it after a split? |
| --- | --- | --- | --- |
| **Vitess / VTGate (MySQL only)** | Not applicable to PostgreSQL. In MySQL, VTGate re-resolves the shard primary through the topology store, so new connections and new transactions follow the recorded primary (**D** for the routing/topology mechanism [S1], [S3]) | Not documented in the pages inspected — recorded as unconfirmed, not assumed | Not documented in the pages inspected |
| **Multigres (pre-release)** | New connections/transactions follow the leader that Multiorch elected (**D:** "smoothly redirect traffic to the new leader" [S7]) | Not documented | Not documented; the project is early-stage [S8] |
| **Pgpool-II** | New connections route to whatever node Pgpool-II considers primary after failover (**D** [S12], [S14]) | **D:** "When a failover is performed, basically Pgpool-II kills all its child processes, which will in turn terminate all the active sessions to Pgpool-II… If the primary server goes down, still all sessions will be disconnected. Health check timeout case will also cause the full session disconnection." [S12] Since 3.6 a session survives a *standby* failure if it does not use that standby, but "if a query is sent while failover is processing, the session will be disconnected" [S12] | **L:** Pgpool-II marks the failed node down and stops routing to it, re-attaching only after recovery. If the old primary is still reachable and still believes it is primary, only `detach_false_primary` (based on `pg_stat_wal_receiver`) will detach it — and only the leader watchdog judges that, without consensus [S12]. Pgpool-II does not fence the node at OS/network level; reachability of the old primary is decided by the operator's script |
| **PgCat** | **D/L:** new connections only, and only away from broken replicas; "the primary can never be banned" means a dead primary is never re-pointed [S19] | **L:** the server connection is gone; nothing in the documented feature set re-executes an open transaction. Client sees a connection error | **D/L:** yes — because the primary is never banned and never re-elected, whatever answers at the configured primary address keeps receiving primary traffic [S19] |
| **PgDog** | **D/L:** new connections/transactions are redirected once PgDog observes a replica promoted, driven by replication-state monitoring (`lsn_check_delay`, `role = "auto"`) [S21] | Not documented | Not documented; PgDog's rotation follows health checks and roles, so an old primary that still presents as primary would be a misconfiguration it does not describe handling [S21] |
| **Odyssey** | **D:** per-connection host selection by `target_session_attrs` [S24] | **L:** no transaction-level protection is documented; an open transaction is bound to its server connection | **L:** only if the old primary no longer satisfies the attribute the client asked for (e.g. `read-write`). After a network split where the old primary never demoted, it still reports writable and is still eligible — which is precisely the split-brain case |
| **PgBouncer** | **D:** no detection and no failover; the mapping changes only via DNS, `RELOAD` or `RECONNECT` [S28] | **D/L:** server connections are reopened on `RECONNECT`; an in-flight transaction on a dead primary fails. No replay is documented [S28] | **D/L:** yes, until DNS/config changes — the configured host keeps receiving traffic [S28] |
| **HAProxy + `pgsql-check`** | **D/L:** new TCP connections only; and since the check cannot tell standby from primary, even new connections may land on a standby unless an extra probe is added [S31] | **L:** existing TCP streams are bound to the backend; a failed backend breaks them. No transaction awareness | **D/L:** yes — HAProxy has no notion of "the old primary"; it keeps forwarding to any backend that passes the check [S31] |

**Interpretation (L).** Only Pgpool-II documents session-level consequences at all, and its answer is "all sessions to the primary are disconnected" [S12]. No candidate documents transaction replay, in-doubt resolution or a two-phase outcome for the transaction that was committing at the moment of promotion. Any R1 claim about in-flight behaviour beyond "the session fails and the application must handle it" is therefore unsupported by these sources.

## 6. What any of this adds over a plain primary-following proxy

Taken only from the documented behaviour above:

- **Detection.** Pgpool-II adds health checks with retries, `failover_on_backend_error`/`failover_on_backend_shutdown`, quarantine of a suspected node when quorum is absent, and `detach_false_primary` for the duplicate-primary case [S12], [S15]. PgCat and PgDog add health checks that re-route *away* from broken nodes [S19], [S21]. Odyssey and HAProxy add only per-connection/role or liveness selection [S24], [S31]. PgBouncer adds nothing [S28].
- **Decision.** Pgpool-II's watchdog is the only candidate with a documented quorum and consensus protocol among its own nodes [S15]. That is a coordination mechanism — but among proxies, not among database nodes, and it selects *whether to detach*, not *whether to promote*.
- **Action.** No candidate promotes. Pgpool-II delegates to `failover_command` (sample: `pg_ctl promote` over SSH) [S12], [S13], [S14]; PgDog explicitly waits for an external orchestrator [S21]; Vitess and Multigres delegate to VTOrc/Multiorch with a topology-store lock [S3], [S7].
- **Fencing.** None of the inspected components documents fencing of the old primary. Pgpool-II self-fences a Pgpool node on total network loss and can detach a "false primary" from its own view [S12], [S15]; that is a routing decision, not a guarantee that the old primary cannot accept writes from other clients.
- **Topology.** Vitess and Multigres both keep a separate consistent store (etcd/ZooKeeper/Consul; etcd only, respectively) [S1], [S7]. The single-node proxies keep topology in their own configuration file, which means topology *changes* are operator actions (edit + reload / DNS) [S19], [S28].

**Interpretation (E, not sourced).** Read against PRD ODH-RES-002 ("Declare actual fault domains, automatic takeover and task interruption/resumption, dependency conditions, partitions and stale-leader fencing"), the gap that remains after any of these proxies is stale-leader fencing and the promotion authority. A router cannot supply either from inside the PostgreSQL protocol stream, because it sees only client traffic and whatever it is told by the server it is talking to.

## Unconfirmed

1. **Vitess PostgreSQL history.** Whether any experimental PostgreSQL code ever existed in a Vitess branch is not established here. What is established: the RFC is labelled `Won't Implement` [S2], the current docs describe MySQL/Percona only [S1], and no PostgreSQL release appears in the release index [S5]. No claim is made about deleted or never-merged code.
2. **In-flight transaction handling at promotion** for Vitess/VTGate (MySQL), Multigres, PgDog, Odyssey and HAProxy. Not documented in the pages inspected; deliberately not inferred.
3. **PgCat maintenance.** Last application release 2024-08-30 [S20]; commit activity, issue triage and security handling were not measured, so "unmaintained" is not asserted, only "no new application release in more than two years".
4. **Odyssey release years.** The release feed prints day and month without a year for recent entries [S26]; the versions are recorded, the years are not.
5. **HAProxy primary detection.** The conclusion that `pgsql-check` cannot distinguish primary from standby is derived from the documented check sequence [S31] and corroborated by a third-party write-up [S33]; no upstream statement saying so verbatim was located in the bounded search.
6. **Pgpool-II 4.7 documented PostgreSQL ceiling.** Documentation says "7.4 and higher" [S11] and the 4.7 walk-through uses 18.0 [S16]; no page states a tested maximum, so "supports 18 and therefore 16" is a documentation reading, not a certification.
7. **Multigres production readiness and licence file.** Readiness comes from the project's own README [S8]; the Apache-2.0 statement comes from the Supabase announcement [S6], not from the repository `LICENSE` file, which was not fetched.

## Sources

Retrieved 2026-11-30. Version paths, tags and dates scope the evidence.

- **S1:** Vitess docs v25.0, [What Is Vitess](https://vitess.io/docs/25.0/overview/whatisvitess/) — MySQL/Percona-only scope; topology service (etcd, ZooKeeper, Consul) as a core component; VTGate as a MySQL-protocol proxy.
- **S2:** vitessio/vitess issue [#7084 "RFC: Postgres support"](https://github.com/vitessio/vitess/issues/7084) — label `Status: Won't Implement`; maintainer statement of 2021-05-25; the RFC's own list of MySQL-specific work (parser, mysqlctl/vtorc, VReplication).
- **S3:** Vitess docs v25.0, [VTOrc architecture](https://vitess.io/docs/25.0/reference/vtorc/architecture/) — fault detection/repair; coordination through the central topology server's shard lock.
- **S4:** Vitess docs v25.0, [vtorc program reference](https://vitess.io/docs/25.0/reference/programs/vtorc/) — `--topo-implementation`, `--topo-global-server-address`, etcd/Consul/ZooKeeper lock flags.
- **S5:** Vitess docs, [Releases](https://vitess.io/docs/releases/) — v24.0.4 (2026-10-01), v24.0.0 GA 2026-04-30; v23.0.7 (2026-10-01).
- **S6:** Supabase, [Announcing Multigres: Vitess for Postgres](https://supabase.com/blog/multigres-vitess-for-postgres), dated 2025-06-10 — "Vitess … (it doesn't work for Postgres)"; Apache-2.0.
- **S7:** multigres/multigres, [docs/architecture.md](https://github.com/multigres/multigres/blob/main/docs/architecture.md) — etcd-only toposervers; Multiorch manages failovers; Multigateway redirects traffic to the new leader.
- **S8:** multigres/multigres, [README](https://github.com/multigres/multigres/blob/main/README.md) — "currently in the early stages of development".
- **S9:** PlanetScale, [PlanetScale for Postgres is now GA](https://planetscale.com/blog/planetscale-for-postgres-is-generally-available) — "Neki is not a fork of Vitess" (vendor statement, managed offering).
- **S10:** pgpool.net, [project front page / latest news](https://www.pgpool.net/mediawiki/index.php/Main_Page) — "Pgpool-II 4.7.3, 4.6.8, 4.5.13, 4.4.18 and 4.3.21 officially released", 2026-09-29.
- **S11:** Pgpool-II docs (latest), [What is Pgpool-II?](https://www.pgpool.net/docs/latest/en/html/intro-whatis.html) — automatic failover definition; "at least 3 Pgpool-II nodes" for split-brain avoidance; "Supported PostgreSQL server's versions are 7.4 and higher".
- **S12:** Pgpool-II docs (latest), [Failover and Failback](https://www.pgpool.net/docs/latest/en/html/runtime-config-failover.html) — `failover_command`, `follow_primary_command`, session disconnection notes, `detach_false_primary`, `auto_failback`.
- **S13:** pgpool2 source, [failover.sh.sample](https://raw.githubusercontent.com/pgpool/pgpool2/refs/heads/master/src/sample/scripts/failover.sh.sample) — `## Promote Standby node.` + `pg_ctl -D … -w promote` over SSH.
- **S14:** Pgpool-II docs (latest), [pcp_promote_node](https://www.pgpool.net/docs/latest/en/html/pcp-promote-node.html) — "does not actually promote standby PostgreSQL backend … users have to promote standby PostgreSQL outside Pgpool-II".
- **S15:** Pgpool-II docs (latest), [Watchdog](https://www.pgpool.net/docs/latest/en/html/runtime-watchdog-config.html) — quorum/consensus parameters, half-votes split-brain warning, quarantine semantics, watchdog self-fencing.
- **S16:** Pgpool-II docs (latest), [Example of streaming replication configuration](https://www.pgpool.net/docs/latest/en/html/example-cluster.html) — Pgpool-II 4.7.0 with PostgreSQL 18.0; passwordless SSH; VIP commands; `pgpool_recovery`; health-check roles.
- **S17:** pgpool2 source, [COPYING](https://raw.githubusercontent.com/pgpool/pgpool2/master/COPYING) — permissive BSD-style licence, PgPool Global Development Group.
- **S18:** Pgpool-II docs (latest), [Release 4.7.0](https://www.pgpool.net/docs/latest/en/html/release-4-7-0.html) — Release Date 2025-12-23; PostgreSQL 18 parser import; protocol 3.2 support.
- **S19:** postgresml/pgcat, [README](https://raw.githubusercontent.com/postgresml/pgcat/main/README.md) — feature table (failover reroutes around broken replicas), "The primary can never be banned", MIT licence.
- **S20:** postgresml/pgcat, [releases](https://github.com/postgresml/pgcat/releases) and [`v1.2.0` release metadata](https://api.github.com/repos/postgresml/pgcat/releases/tags/v1.2.0) — `published_at` 2024-08-30; subsequent `pgcat-0.2.x` Helm-chart releases.
- **S21:** pgdogdev/pgdog, [README](https://raw.githubusercontent.com/pgdogdev/pgdog/main/README.md) — replication-state monitoring and write redirection "if a replica is promoted"; "doesn't replace tools like Patroni"; health checks; `role = "auto"`.
- **S22:** pgdogdev/pgdog, [LICENSE](https://raw.githubusercontent.com/pgdogdev/pgdog/main/LICENSE) — GNU AGPL v3.
- **S23:** pgdogdev/pgdog, [releases](https://github.com/pgdogdev/pgdog/releases) — top release `v0.1.66`, dated 19 Nov.
- **S24:** yandex/odyssey, [docs/features/tsa.md](https://raw.githubusercontent.com/yandex/odyssey/master/docs/features/tsa.md) — `target_session_attrs` since 1.4.1; `read-write` / `read-only` / `prefer-standby` / `any`; multi-host storage requirement.
- **S25:** yandex/odyssey, [docs/about/license.md](https://raw.githubusercontent.com/yandex/odyssey/master/docs/about/license.md) — BSD-3-Clause, Yandex LLC 2018.
- **S26:** yandex/odyssey, [releases](https://github.com/yandex/odyssey/releases) — `v1.5.3`, `1.6.0-rc1`.
- **S27:** pgbouncer.org, [release news](https://www.pgbouncer.org/) — PgBouncer 1.26.1 (2026-10-14), 1.26.0 (2026-09-23).
- **S28:** pgbouncer.org, [FAQ "How to failover"](https://www.pgbouncer.org/faq.html) — "PgBouncer does not have internal failover-host configuration nor detection"; DNS / `RELOAD` / `RECONNECT`.
- **S29:** pgbouncer.org, [features](https://www.pgbouncer.org/features.html) — pooling modes only; no availability feature claimed.
- **S30:** pgbouncer source, [COPYRIGHT](https://raw.githubusercontent.com/pgbouncer/pgbouncer/master/COPYRIGHT) — ISC licence.
- **S31:** HAProxy 3.2.28, [Configuration Manual](https://docs.haproxy.org/3.2/configuration.html), section `option pgsql-check user <username>` — StartupMessage plus Authentication/ErrorResponse only; "a basic but useful test".
- **S32:** haproxy source, [LICENSE](https://raw.githubusercontent.com/haproxy/haproxy/master/LICENSE) — GPLv2 core, LGPL exportable headers, OpenSSL linking exemption.
- **S33 (secondary, flagged):** Percona blog, [Configure HAProxy with PostgreSQL Using Built-in pgsql-check](https://www.percona.com/blog/configure-haproxy-with-postgresql-using-built-in-pgsql-check/) — third-party account of the same limitation and of the external role-check workaround; used only as corroboration, not as the basis of the finding.

Rejected or deprioritised: PlanetScale marketing beyond the Neki statement (vendor positioning, not component behaviour) [S9]; DeepWiki/aggregator pages describing Multigres internals (derived, preferred the project's own `docs/architecture.md`) [S7]; search-result summaries that asserted Vitess "supports Postgres" without a release or documentation reference (contradicted by [S1], [S2], [S5]).
