# Proxy-free availability of the platform-managed PostgreSQL behind HMS, Ranger and Airflow

**Research date:** 2026-11-30 (environment clock). **Context:** [Establish what proxy-free availability the platform-managed PostgreSQL can actually provide](https://github.com/jayyu-asl/OpenDataHub/issues/44); feeds the HA amendment of [Choose the Batch Lakehouse & HA artifact, runtime, and OS baseline](https://github.com/jayyu-asl/OpenDataHub/issues/24) and [Choose batch-path HA topology, resource budgets, and failure contracts](https://github.com/jayyu-asl/OpenDataHub/issues/27).

## Scope and evidence standard

This is a public-primary-source, documentation study of one question: the R1 HA overlay excludes a platform-provided load balancer/VIP, while the data path's Hive Metastore, Ranger Admin and Airflow metadata need a PostgreSQL database. The report records only what upstream and vendor documentation states about client-side failover, consumer configuration, failover managers, and PostgreSQL's own requirements. **No database was deployed, no promotion was executed, no connection was killed, and no benchmark was run.** Nothing here is a recommendation, a supported-combination claim, or evidence that any mechanism works in OpenDataHub.

**D** = officially documented capability or tagged implementation evidence. **L** = an explicit documented limitation or an absence of documented behaviour where behaviour would otherwise have to exist. **E** = a combination whose behaviour is asserted nowhere and would require an experiment.

A statement sourced from Cloudera documentation is evidence **about CDP only**; it is used as a comparison anchor and says nothing about OpenDataHub.

## Version anchors

Documentation is rolling for several components, so the anchors below fix what was actually read on the research date. PostgreSQL 19.0 (released 2026-11-19) is the current major and PG 18.7 the current minor of 18; `/docs/current/` resolved to version 19 in the retrieved pages [S5, S7]. pgJDBC's current documentation describes the 42.7 line, whose latest release on the research date was 42.7.15 (2026-11-23) [S1, S2]. psycopg 3 documentation served a 3.3.x development version [S10, S11]. Hive documentation was the rolling `/docs/latest/` site [S12, S13]; Ranger evidence comes from the `release-ranger-2.9.0` tag [S14, S15]; Airflow, SQLAlchemy and the failover projects were read at their current stable/main documentation [S16–S33]; Cloudera pages are the versions named in each URL (Cloudera Manager 7.13.1/7.13.2, CDP Private Cloud Base 7.1.9) [S34–S37].

Version anchoring is decision-relevant here, not cosmetic: as of the research date the documentation support windows of the failover projects lag the current PostgreSQL major (Patroni documents PostgreSQL "9.3 to 18" [S21]; repmgr 5.5.0 documents "PostgreSQL 13 - PostgreSQL 18" [S27]; `pg_auto_failover` v2.2 added PostgreSQL 17 support [S33]). That is a documentation-range statement, not a claim that PostgreSQL 19 is incompatible.

## 1. Client-side failover in pgJDBC and libpq/psycopg

### 1.1 Documented mechanisms

**D — libpq accepts multiple hosts and a primary-targeting mode.** `host`, `hostaddr` and `port` accept comma-separated lists; "all the hosts and addresses will be tried in order, until one succeeds. If none of the hosts can be reached, the connection fails. If a connection is established successfully, but authentication fails, the remaining hosts in the list are not tried." [S4] `target_session_attrs` has six modes — `any` (default), `read-write`, `read-only`, `primary`, `standby`, `prefer-standby` — and is described as "typically used in combination with multiple host names to select the first acceptable alternative among several hosts"; `read-write` requires that the server is not in hot standby mode **and** that `default_transaction_read_only` is `off` [S3]. `load_balance_hosts` controls host ordering and documents the per-connection boundary: "Once a connection attempt is successful no other hosts and addresses will be tried … Once successfully connected, subsequent queries on the returned connection will all be sent to the same server." [S3]

**D — `hostaddr` trades name resolution for constraints.** `hostaddr` without `host` fails if the authentication method requires a host name, and "a host name is required for GSSAPI or SSPI authentication methods, as well as for `verify-full` SSL certificate verification" [S3]. A Kerberos- or `verify-full`-protected deployment therefore cannot express the failover list as bare addresses; it needs per-node host names.

**D — pgJDBC accepts multiple hosts and a primary-targeting mode.** The documented example is `jdbc:postgresql://node1,node2,node3/accounting?targetServerType=primary`; `targetServerType` accepts `any`, `primary`, `master`, `slave`, `secondary`, `preferSlave`, `preferSecondary`, `preferPrimary`, and "the primary/secondary distinction is currently done by observing if the server allows writes". `loadBalanceHosts` defaults to `false`, so "hosts are connected in the given order". `hostRecheckSeconds` defaults to `10` and "controls how long in seconds the knowledge about a host state is cached in JVM wide global cache" [S1].

**D — psycopg 3 inherits libpq's connection semantics.** `psycopg.connect()` takes a libpq connection string (`conninfo`) plus overriding kwargs and links libpq's accepted connection parameters; the docs describe "the libpq connection wrapper underlying the `Connection`" [S10]. *(Researcher interpretation: multi-host lists and `target_session_attrs` therefore pass through as libpq parameters; psycopg's own pages do not name those two parameters, so this is a bridge between two documented facts rather than a quoted psycopg statement.)*

**L — none of the three documents migration of an established connection.** Every documented host-selection statement is scoped to the connection attempt or to "the returned connection". No driver page promises to move a live session, replay an in-flight transaction, or re-open a broken connection on the consumer's behalf.

### 1.2 What happens during promotion

**D/interpretation.** After a standby is promoted, the *name* that was a standby becomes writable, and the old primary becomes read-only or disappears. A client configured with `target_session_attrs=read-write` (or `targetServerType=primary`) that opens a *new* connection after the promotion therefore selects the promoted node, because the documented predicate is exactly "read-write session" / "server allows writes" [S3, S1]. Consequences that the sources state directly:

- **D** — connections already checked out stay pinned to the server they reached; queries are "all be sent to the same server" [S3].
- **D** — pgJDBC caches host state JVM-wide for `hostRecheckSeconds` (default 10 s), so a freshly promoted primary can still be treated by a *new* connection attempt according to a stale "can't connect" entry until the cache expires [S1].
- **D** — a pooled connection that survived the promotion may be logically wrong even when TCP is intact: `psycopg_pool` "doesn't actively check the state of the connections held in its state", so "the application might be served a connection in a broken state" unless a `check` callback is configured [S11]; SQLAlchemy documents `pool_pre_ping` as the equivalent defence for pooled connections [S19].
- **D** — nothing in the driver layer retries a failed statement. Retry is a property of the consumer's pool/engine configuration or of the consumer itself.

### 1.3 What happens during a hung primary

This is the case where the primary neither answers nor closes the socket. The documented pieces are asymmetric:

- **D** — libpq's `connect_timeout` applies *per host*: "This timeout applies separately to each host name or IP address. For example, if you specify two hosts and `connect_timeout` is 5, each host will time out if no connection is made within 5 seconds" [S3]. A list of three hosts therefore multiplies the worst-case wait.
- **D** — whether that timeout also bounds the `target_session_attrs` probe issued *after* the transport connection succeeds is not stated anywhere in the parameter documentation [S3]; this is recorded as unconfirmed below (the probe is a query, and the docs describe `connect_timeout` as bounding connection establishment).
- **D** — pgJDBC separates the two phases explicitly: `connectTimeout` (default `10` seconds) "used for socket connect operations", and `socketTimeout` (default `0`) for "socket read operations", where a value of zero means the timeout is disabled [S1]. A hung server that completes the TCP handshake but never answers therefore blocks a default-configured pgJDBC connection indefinitely; bounding it is a configuration act, not a default.
- **L** — a hung primary is not the same fault as a dead primary for any of these mechanisms. The promoted standby can be writable while the old primary is still reachable for a while, so a client that still holds a session to the old node must fail before it can be redirected, and a server-side hung session may consume a connection until a TCP timeout or keepalive fires. Neither driver page defines a "hung primary" state machine.

## 2. Can HMS, Ranger Admin and Airflow carry a failover connection string?

The three consumers differ: two configure a JDBC URL, one configures a SQLAlchemy URL. Multi-host syntax is a *driver* feature, so the question per consumer is whether the consumer passes the string through unchanged and whether it documents anything about reconnection.

### 2.1 Hive Metastore — `javax.jdo.option.ConnectionURL`

- **D** — the documented parameter is "Connection URL for the JDBC driver", paired with `javax.jdo.option.ConnectionDriverName`; the supported-RDBMS table gives single-endpoint shapes, for PostgreSQL `jdbc:postgresql://<HOST>:<PORT>/<SCHEMA>` with `org.postgresql.Driver` [S12].
- **D** — persistence goes through DataNucleus, and the JDBC connection pool is HikariCP from Hive 3.0 onwards (`datanucleus.connectionPoolingType`), with `hive.metastore.connect.retries` defaulting to `3` ("Number of retries while opening a connection to metastore") [S13].
- **D** — Hive's documented high availability for metadata is *metastore-service* HA, not database HA: "The Metastore service is stateless. This allows you to start multiple instances of the service", with clients using `metastore.thrift.uris` and `metastore.thrift.uri.selection` (`RANDOM`/`SEQUENTIAL`) [S12].
- **L** — no Hive page documents multi-host JDBC URLs, primary targeting, or post-promotion reconnection for `javax.jdo.option.ConnectionURL`. *(Researcher interpretation: because the value is handed to the JDBC driver as-is, a pgJDBC multi-host URL with `targetServerType=primary` is syntactically expressible; Hive documents neither that combination nor its own recovery behaviour, so it is **E**, not D.)*
- **D** — the DataNucleus/HikariCP layer means the pool, not the driver, owns reconnection attempts; Hive documents the pool type and a connect-retry count only [S13].

### 2.2 Ranger Admin — `db_url` / `ranger.jpa.jdbc.url`

- **D** — the 2.9.0 installer template exposes `DB_FLAVOR`, `db_host`, `db_name`, `db_user`, `db_ssl_*`, and an explicit override pair `is_override_db_connection_string` / `db_override_connection_string` ("For over-riding the jdbc url") [S14]. The runtime property consumed by the admin webapp is `ranger.jpa.jdbc.url`, with pool settings `ranger.jpa.jdbc.maxpoolsize` (40), `minpoolsize` (5), `idletimeout`, `maxlifetime`, and `ranger.jpa.jdbc.preferredtestquery` = `select 1` [S15].
- **L** — Ranger's configuration surface is a *single* JDBC URL. There is no documented multi-host form, no documented primary-targeting option, and no documented post-promotion reconnection contract. The documented pool knobs (test query, max lifetime, idle timeout) are the only stated mechanism for retiring stale connections [S15].
- **Unconfirmed** — the property name `db_url` used in the issue does not appear in the 2.9.0 `install.properties`; the equivalent is `db_host`/`db_name` plus `db_override_connection_string`, and the runtime name is `ranger.jpa.jdbc.url`. The `db_url` spelling may come from an older release line or from Ambari/Cloudera service descriptors; this was not verified. *(Researcher interpretation: the override property is the natural place a multi-host URL would be placed; Ranger documents no behaviour for that case.)*

### 2.3 Airflow — `sql_alchemy_conn`

- **D** — the metadata database URL is `sql_alchemy_conn` in `[database]` (or `AIRFLOW__DATABASE__SQL_ALCHEMY_CONN`), formatted per SQLAlchemy; psycopg 3 is the default sync driver, and the async engine URL is derived from the same value when `sql_alchemy_conn_async` is unset [S16].
- **D** — Airflow's own page states that "SQLAlchemy supports multiple fallback hosts for the psycopg2, psycopg, and asyncpg PostgreSQL dialects", accepting repeated `host=<host>:<port>` parameters, and links SQLAlchemy's "Specifying multiple fallback hosts" and "Multihost Connections" sections [S16, S18]. SQLAlchemy documents that these hosts are connection points tried at connect time [S18].
- **D** — Airflow recommends a proxy independently of failover: "we recommend to use PGBouncer as database proxy for all Postgres production installations", described as making connectivity "much more resilient to temporary network problems" [S16]; the scheduler page repeats the recommendation [S17].
- **D** — Airflow's multi-scheduler HA is built *on* the metadata database: it uses "the existing metadata database" instead of "direct communication or consensus algorithm between schedulers (Raft, Paxos, etc.) nor another consensus tool", relying on database row-level locks (`SELECT … FOR UPDATE`) [S17]. The metadata database is therefore on the critical path of scheduler coordination, and PostgreSQL/MySQL are the documented "optimal" backends [S17].
- **L** — Airflow documents no post-promotion contract. Neither page describes what happens to in-flight tasks or engine connections when the writable node changes; the documented mitigations are generic SQLAlchemy pool behaviour and the PgBouncer recommendation [S16, S18, S19].

## 3. Maintained streaming-replication failover options

All four options below replicate the same way (PostgreSQL streaming replication). They differ in *what decides* a promotion and in whether they supply an endpoint.

### 3.1 Patroni

- **D — release/licence/runtime.** Patroni 4.1.5, released 2026-08-12 [S20]; MIT licence [S25]; a Python template that "supports a variety of distributed configuration stores like ZooKeeper, etcd, Consul or Kubernetes" and (as documented) PostgreSQL "9.3 to 18" [S21]. Installation extras name the DCS client libraries: `etcd3`, `consul`, `zookeeper` (kazoo), `kubernetes`, `exhibitor`, and a deprecated `raft` [S21].
- **D — ZooKeeper is a first-class DCS.** The YAML reference documents a `ZooKeeper` section: `hosts` as a list of `host:port` members, optional `use_ssl`, `cacert`, `cert`, `key`, with the note that `kazoo>=2.6.0` is required for SSL [S22]. So a Patroni deployment needs a ZooKeeper ensemble as an *additional* stateful service, not a file on the database hosts.
- **D — promotion logic.** A leader lock with a TTL in the DCS; when it expires, members run a "leader race" and the first to take the lock promotes itself [S26]. `synchronous_mode`/quorum and `maximum_lag_on_failover` are documented replication choices [S21].
- **D — split-brain fencing.** Because "having multiple PostgreSQL servers running as primary can result in transactions lost due to diverging timelines", Patroni stops PostgreSQL when leader-lock updates fail and additionally supports watchdog devices that reset the host if the keepalive stops; with `watchdog_mode: required` a node "will refuse to become leader" if the watchdog cannot be armed [S23]. Watchdogs are documented as Linux-watchdog-device only [S23].
- **D — DCS outage behaviour.** `failsafe_mode` allows the primary to keep running during a DCS outage only if it can reach *all* known members over the REST API; if one member does not answer, the primary is demoted [S24].
- **L/asymmetry — no endpoint of its own.** Patroni documents health/role REST endpoints and ships "an HAProxy configuration for a single application endpoint" [S21]. Nothing in the documentation makes a database endpoint follow the leader; endpoint continuity has to come from an external proxy/VIP or from the consumer's multi-host string. *(Researcher interpretation: Patroni is proxy-free in the sense that it does not *require* a proxy to promote, but the documented single-endpoint story is HAProxy.)*

### 3.2 repmgr

- **D — release/licence/runtime.** repmgr 5.5.1 released 2026-11-05 [S27]; documentation 5.5.0 "for use with PostgreSQL 13 - PostgreSQL 18" [S27]; GPLv3 [S30]. It needs no separate DCS cluster — Patroni's own FAQ contrasts the two: "Software like repmgr performs communication among the nodes to decide when actions should be taken. Patroni on the other hand relies on the state stored in the DCS" [S26].
- **D — promotion logic.** `repmgrd` monitors the upstream node (`connection_check_type` ping/connection/query, `reconnect_attempts` default 6, `reconnect_interval` default 10 s) and with `failover=automatic` runs `promote_command`/`follow_command` [S29].
- **D — quorum aid.** A witness server is "a normal PostgreSQL instance which is not part of the streaming replication cluster" whose purpose is "to provide proof that it is the primary server itself which is unavailable, rather than e.g. a network split"; it "will only be useful if repmgrd is in use" [S28]. `primary_visibility_consensus` is the corresponding option [S29].
- **D — fencing is an operator/architecture concern, not automatic.** repmgr defines fencing as: "following the promotion of a new standby, it's essential that the previous primary does not unexpectedly come back on line … the failed primary should be isolated from applications, i.e. 'fenced off'" [S27], and documents a reference pattern "Configuring repmgrd and pgbouncer to fence a failed primary node" — i.e. a proxy in the documented fencing recipe [S29].
- **L — no endpoint management.** repmgr's documented failover output is a promoted node and followers re-pointed; no VIP, proxy, or connection-routing feature is documented.

### 3.3 `pg_auto_failover`

- **D — release/licence/runtime.** v2.2 released 2025-04-03, which added PostgreSQL 17 support and dropped 11/12 [S33]; PostgreSQL Licence [S33]; the project's documentation states that "the project is now orphaned in terms of financial support: maintenance and development happen on volunteers' free time" [S32].
- **D — architecture.** A `monitor` (a PostgreSQL instance with the `pgautofailover` extension) plus a `keeper` per data node; "the monitor orchestrates a failover when it detects an unhealthy node" and is "the authoritative node that manages global state" [S31]. A monitor outage "has limited impact": it "prevents reacting to other nodes' failures" but "does not affect replication" [S31].
- **D — client-side HA is the documented answer, explicitly.** The architecture page has a "Client-side HA" section: libpq from PostgreSQL 10 onward allows multiple hosts, the page shows `postgresql://host1,host2/dbname?target_session_attrs=read-write` and `host=host1,host2 … target_session_attrs=read-write`, and instructs: "When using pg\_auto\_failover, configure your application connection string to use the primary and the secondary server host names, and set `target_session_attrs=read-write` too, so that your application automatically connects to the current primary, even after a failover occurred." [S31]. No proxy appears anywhere on that page.
- **D — synchronous by default.** Writes block until a standby has received them; when the standby is unhealthy the primary switches to `wait_primary` with `synchronous_standby_names = ''`, which "also disables failover, since the standby might get arbitrarily far behind" [S31].

### 3.4 Native streaming replication with manual promote

- **D — promotion is an explicit command.** `pg_ctl promote` "commands the standby server that is running in the specified data directory to end standby mode and begin read-write operations" [S9]; the failover section names `pg_ctl promote` or `pg_promote()` as the trigger [S6].
- **D — no failure detection is provided.** "PostgreSQL does not provide the system software required to identify a failure on the primary and notify the standby database server. Many such tools exist and are well integrated with the operating system facilities required for successful failover, such as IP address migration." [S6]
- **L — endpoint continuity is entirely outside PostgreSQL.** Nothing in the server documentation changes where a client connects; the documented rejoin path after the old primary returns is `pg_rewind` or a rebuilt standby [S6].

## 4. What PostgreSQL itself documents as required for safe failover

- **D — fencing against two primaries.** "If the primary server fails and the standby server becomes the new primary, and then the old primary restarts, you must have a mechanism for informing the old primary that it is no longer the primary. This is sometimes known as STONITH … which is necessary to avoid situations where both systems think they are the primary, which will lead to confusion and ultimately data loss." [S6] The same section notes a third "witness server" can prevent some inappropriate failovers, and that a failover leaves a "degenerate state" requiring a standby to be recreated [S6].
- **D — quorum is a property of `synchronous_standby_names`.** `[FIRST] num_sync (list)` is priority-based; `ANY num_sync (list)` is "quorum-based synchronous replication" where commits wait for "at least num_sync listed standbys"; synchronous standbys are only those "currently connected and streaming data in real-time" [S8]. With no names configured, "synchronous replication is not enabled and transaction commits will not wait for replication" [S8].
- **D — what a commit waits for is a dial, not a guarantee.** `synchronous_commit` values `remote_apply`, `on`, `remote_write`, `local`, `off`; only `remote_apply` yields standby query consistency, and `on`/`remote_write` do not guarantee durability on the standby after an OS-level crash [S7]. The documented table (Table 19.1) maps each value to local durability, standby durability after PG crash, standby durability after OS crash, and standby query consistency [S7].
- **D — failure detection has documented timers.** `wal_sender_timeout` and `wal_receiver_timeout` default to 60 seconds and terminate inactive replication connections so a crash or network outage is noticed [S8].
- **D — promotion can stall for external reasons.** On a standby with `wal_level=replica` and a valid logical slot at the end of recovery, "promotion waits until every process has refreshed its setting"; a backend blocked writing to a stopped client can delay promotion, logged every 5 seconds, and `tcp_user_timeout` is the documented bound [S6].
- **L — the server documents no automatic-failover implementation.** The requirement list (detect, fence, promote, re-create a standby) is stated, and the software to satisfy it is explicitly left to external tools [S6].

## 5. Cloudera comparison anchor (evidence about CDP only)

- **D** — CDP requires a customer-provided external database for production: the embedded PostgreSQL bundled with Cloudera Manager and Cloudera Runtime "is not supported in production environments. For production environments, you must configure your cluster to use dedicated external databases", with documented latency below 10 ms between Cloudera Manager Server and the database [S34].
- **D** — CDP does not supply RDBMS HA. "Cloudera expects HA solutions for RDBMS to be transparent to Cloudera software, and therefore are not supported and debugged by Cloudera. It is the responsibility of the customer to provision, configure, and manage the RDBMS HA deployment, so that Cloudera software behaves as it would when interfacing with a single, non-HA service." [S34]
- **D** — CDP forbids the load-balancing reading of "HA": "Cloudera components are not designed for and do not support load balanced deployments of any kind. Any HA strategy involving multiple active RDBMS services must ensure all connections are routed to a single RDBMS service at any given time" [S34]. Cloudera also states it "cannot reasonably test and certify" each HA strategy per RDBMS [S34].
- **D** — the documented CDP pattern is a proxy in front of the primary: "You must first enable the Postgres HA setup with load balancer configured as HA Proxy. Cloudera Manager server application connects to the primary database node through the HA proxy. The HA proxy has exactly one backend server in configuration which is the cluster's primary database." [S35] The companion configuration page has the operator put a single "[postgres HA host]" into `com.cloudera.cmf.orm.hibernate.connection.url` [S36] — i.e. the HA layer is addressed as one endpoint, not as a multi-host list.
- **D** — a documented PostgreSQL-HA-specific mitigation is a pool test query: "If you are using PostgreSQL High Availability (HA), then add the following property to the /etc/cloudera-scm-server/db.properties file … `com.cloudera.cmf.orm.hibernate.c3p0.preferredTestQuery="select pg_current_wal_lsn()"`" [S34].
- **D** — Cloudera's *server*-level HA (two Cloudera Manager instances sharing one PostgreSQL database) is fronted by a load balancer and documents a 4–6 s failover window during which "any incoming API calls will be dropped" and are not retried [S37]. That is CM-server availability, not database availability, and it depends on a load balancer the R1 overlay excludes.
- **L** — no Cloudera page retrieved endorses a specific streaming-replication failover manager (Patroni, repmgr, `pg_auto_failover`); the documented material is generic "make your RDBMS HA transparent" guidance plus an HAProxy example [S34, S35].

## 6. Per-option summary

"Endpoint continuity" is scored for the *consumer*: does the consumer's configured connection string/endpoint keep working across a promotion without a proxy or an operator.

| Option | Promotion is triggered by | Endpoint continuity for the consumer | Proxy/VIP-dependent | Operator action |
| --- | --- | --- | --- | --- |
| libpq/psycopg multi-host + `target_session_attrs=read-write` (S3, S4, S10) | Whatever promoted the standby (external) | Automatic for each **new** connection; live sessions are not migrated; pool must be configured to detect the break (S11, S19) | No | None for the endpoint; the consumer must open a new connection |
| pgJDBC multi-host + `targetServerType=primary` (S1) | External | Automatic for each new connection, subject to `hostRecheckSeconds` (10 s) host-state cache; `socketTimeout` disabled by default | No | None for the endpoint |
| Patroni + DCS (etcd/Consul/ZooKeeper/Kubernetes) (S20–S26) | Patroni leader race on DCS lease expiry | **Proxy/VIP-dependent** unless the consumer itself uses a multi-host string; Patroni documents HAProxy for a single endpoint | Yes for a single endpoint (or client multi-host) | None for promotion; DCS and watchdog must be operated; `pause`/`failsafe_mode` change behaviour |
| repmgr + `repmgrd` (S26–S30) | `repmgrd` runs `promote_command` on `failover=automatic` | **Operator/proxy-dependent**; no documented endpoint feature; fencing of the old primary documented as a proxy pattern (pgbouncer) | Optional proxy used for fencing, not routing | Fencing of the old primary is an explicit operator/architecture duty |
| `pg_auto_failover` (S31–S33) | Monitor state machine | **Automatic via the documented client-side connection string** (`host1,host2` + `target_session_attrs=read-write`); no proxy in the documented pattern | No | None in the documented pattern; a monitor outage freezes failover decisions |
| Native streaming + manual promote (`pg_ctl promote`, `pg_promote()`) (S6, S9) | Operator | **Manual**: endpoint changes or the consumer's multi-host string does the work | No | Yes — detect, fence (STONITH), promote, recreate a standby |
| Cloudera/CDP documented pattern (anchor only) (S34–S37) | Customer DBA / customer HA stack | **Proxy/VIP-dependent** by documentation (HAProxy with exactly one backend = primary) | Yes | Yes — customer provisions, configures and manages RDBMS HA |

Consumer-side summary (documented configuration only, no verification): HMS can *express* a JDBC URL but documents only a single-endpoint form [S12]; Ranger documents a single JDBC URL plus a pool test query [S14, S15]; Airflow is the only one of the three whose own documentation points at multi-host fallback hosts, through SQLAlchemy [S16, S18]. None of the three documents post-promotion reconnection semantics.

## 7. Contradictions

None found. The sources are consistent on the central point: PostgreSQL promotes servers and the drivers redirect *new* connections; neither layer relocates a live session, and any "single endpoint" story is supplied by a proxy/VIP, a DNS name, or the consumer's own connection string. The one apparent tension is terminological: Cloudera's "Postgres HA" and Patroni's/repmgr's "HA" both mean automatic promotion, but only the Cloudera pattern documents a mandatory proxy in front of the database [S35], while `pg_auto_failover` explicitly documents the opposite (client-side list) [S31]. These are different documented architectures, not conflicting statements about the same mechanism.

## 8. Unconfirmed / missing evidence

1. **Whether `connect_timeout` bounds the `target_session_attrs` probe** after the transport connection succeeds. Not stated in libpq's parameter documentation [S3]; would need a test.
2. **Hung-primary timing for each driver.** Only the individual knobs are documented (`connectTimeout` 10 s / `socketTimeout` 0 in pgJDBC [S1]; per-host `connect_timeout` in libpq [S3]). No documented end-to-end bound, and no documented behaviour for a server that accepts connections but never answers.
3. **HMS behaviour with a multi-host pgJDBC URL.** Syntactically expressible; not documented by Hive. DataNucleus/HikariCP reconnection and `hive.metastore.connect.retries=3` are documented in isolation [S13]; their interaction with a promotion is **E**.
4. **Ranger's `db_url` naming.** The 2.9.0 installer uses `db_host` + `db_override_connection_string`, and the runtime property is `ranger.jpa.jdbc.url` [S14, S15]; the literal `db_url` key was not found in the sources read.
5. **Ranger post-promotion behaviour.** No documented statement about whether the admin webapp recovers without a restart; only pool settings (`preferredtestquery`, `maxlifetime`, `idletimeout`) are documented [S15].
6. **Airflow with repeated `host=` fallback parameters.** Documented as a SQLAlchemy dialect feature [S18] and referenced by Airflow [S16]; Airflow does not document it as a supported metadata-database configuration, nor document primary targeting (`target_session_attrs`) in `sql_alchemy_conn`.
7. **PostgreSQL 19 coverage in the failover projects.** Patroni documents 9.3–18 [S21], repmgr 5.5.0 documents 13–18 [S27], `pg_auto_failover` v2.2 documents 17 [S33]; none documents 19.0, released 2026-11-19 [S5]. Not evidence of incompatibility — evidence of a documentation gap at the research date.
8. **Maintenance status beyond release dates.** `pg_auto_failover` self-describes as orphaned in terms of funding [S32]; Patroni and repmgr shipped releases in 2026 [S20, S27]. No further governance evidence was gathered.
9. **Kerberos/`verify-full` with a multi-host list.** libpq requires host names for GSSAPI/SSPI and `verify-full` [S3]; whether each node's service principal and certificate cover a per-node name is a deployment question the driver docs do not answer.
10. **No cluster-level integration evidence.** Whether HMS, Ranger Admin and Airflow can all be pointed at the same failover construct, and what each does to in-flight work during a promotion, is untested here (**E** for all three).

## Primary-source bibliography

All sources retrieved on the research date. Rolling documentation is marked; version anchors are as stated in the text above.

- **S1:** [pgJDBC — Initializing the Driver (connection parameters, `targetServerType`, `loadBalanceHosts`, `hostRecheckSeconds`, `connectTimeout`, `socketTimeout`)](https://jdbc.postgresql.org/documentation/use/), current 42.7-line documentation.
- **S2:** [pgJDBC changelogs — 42.7.15 dated 2026-11-23](https://jdbc.postgresql.org/changelogs/).
- **S3:** [PostgreSQL 19 — 32.1 Database Connection Control Functions (`host`, `hostaddr`, `connect_timeout`, `target_session_attrs`, `load_balance_hosts`)](https://www.postgresql.org/docs/current/libpq-connect.html).
- **S4:** [PostgreSQL `REL_19_STABLE` `doc/src/sgml/libpq.sgml` — "Specifying Multiple Hosts"](https://raw.githubusercontent.com/postgres/postgres/REL_19_STABLE/doc/src/sgml/libpq.sgml); the rendered page omits this subsection, so the tagged source is cited.
- **S5:** [PostgreSQL versioning policy — 19.0 released 2026-11-19, 18.7 current minor](https://www.postgresql.org/support/versioning/).
- **S6:** [PostgreSQL 19 — 26.3 Failover (STONITH, witness server, `pg_ctl promote`/`pg_promote()`, promotion waits)](https://www.postgresql.org/docs/current/warm-standby-failover.html).
- **S7:** [PostgreSQL 19 — 19.5 Write Ahead Log (`synchronous_commit` and Table 19.1)](https://www.postgresql.org/docs/current/runtime-config-wal.html).
- **S8:** [PostgreSQL 19 — 19.6 Replication (`synchronous_standby_names` FIRST/ANY quorum, `wal_sender_timeout`, `wal_receiver_timeout`)](https://www.postgresql.org/docs/current/runtime-config-replication.html).
- **S9:** [PostgreSQL 19 — `pg_ctl` (`promote` mode)](https://www.postgresql.org/docs/current/app-pg-ctl.html).
- **S10:** [psycopg 3 — `Connection` classes and `connect()` (libpq conninfo and parameter list)](https://www.psycopg.org/psycopg3/docs/api/connections.html), 3.3.x documentation.
- **S11:** [psycopg 3 — Connection pools (`check`, `reconnect_timeout`, "Connection quality")](https://www.psycopg.org/psycopg3/docs/advanced/pool.html), 3.3.10.dev documentation.
- **S12:** [Hive Metastore 3.0 administration — `javax.jdo.option.ConnectionURL`, supported RDBMS table, metastore-service HA](https://hive.apache.org/docs/latest/admin/adminmanual-metastore-3-0-administration/), rolling `/docs/latest/`.
- **S13:** [Hive configuration properties — `datanucleus.connectionPoolingType`, `hive.metastore.connect.retries`](https://hive.apache.org/docs/latest/user/configuration-properties/), rolling `/docs/latest/`.
- **S14:** [Apache Ranger `release-ranger-2.9.0` — `security-admin/scripts/install.properties` (`db_host`, `db_name`, `is_override_db_connection_string`, `db_override_connection_string`)](https://github.com/apache/ranger/blob/release-ranger-2.9.0/security-admin/scripts/install.properties).
- **S15:** [Apache Ranger `release-ranger-2.9.0` — `ranger-admin-default-site.xml` (JPA/JDBC pool settings incl. `ranger.jpa.jdbc.preferredtestquery`)](https://github.com/apache/ranger/blob/release-ranger-2.9.0/security-admin/src/main/resources/conf.dist/ranger-admin-default-site.xml).
- **S16:** [Airflow — Set up a Database Backend (`sql_alchemy_conn`, multi-host fallback hosts note, PgBouncer recommendation)](https://airflow.apache.org/docs/apache-airflow/stable/howto/set-up-database.html), stable docs.
- **S17:** [Airflow — Scheduler (Running More Than One Scheduler, DB requirements, row-level locks, PgBouncer)](https://airflow.apache.org/docs/apache-airflow/stable/administration-and-deployment/scheduler.html), stable docs.
- **S18:** [SQLAlchemy 2.0 — PostgreSQL dialect ("Specifying multiple fallback hosts", "Multihost Connections")](https://docs.sqlalchemy.org/en/20/dialects/postgresql.html).
- **S19:** [SQLAlchemy 2.0 — Connection Pooling (`pool_pre_ping`)](https://docs.sqlalchemy.org/en/20/core/pooling.html).
- **S20:** [Patroni release notes — Version 4.1.5, released 2026-08-12](https://patroni.readthedocs.io/en/latest/releases.html); tagged release [v4.1.5](https://github.com/patroni/patroni/releases/tag/v4.1.5).
- **S21:** [Patroni documentation index — DCS list, PostgreSQL "9.3 to 18", installation extras, HAProxy single application endpoint](https://patroni.readthedocs.io/en/latest/), rolling `latest`.
- **S22:** [Patroni YAML configuration — `ZooKeeper` section (`hosts`, SSL, `kazoo>=2.6.0`), Exhibitor, Kubernetes, deprecated Raft](https://patroni.readthedocs.io/en/latest/yaml_configuration.html).
- **S23:** [Patroni — Watchdog support (split-brain protection, `watchdog_mode: required`, Linux watchdog only)](https://patroni.readthedocs.io/en/latest/watchdog.html).
- **S24:** [Patroni — DCS Failsafe Mode (primary continues only if all members answer)](https://patroni.readthedocs.io/en/latest/dcs_failsafe_mode.html).
- **S25:** [Patroni LICENSE — MIT](https://github.com/patroni/patroni/blob/master/LICENSE).
- **S26:** [Patroni FAQ — comparison with repmgr, leader race, disabling other Postgres managers](https://patroni.readthedocs.io/en/latest/faq.html).
- **S27:** [repmgr 5.5.0 documentation (PostgreSQL 13–18; fencing and witness concepts)](https://repmgr.org/docs/current/index.html); latest release [repmgr v5.5.1, 2026-11-05](https://github.com/EnterpriseDB/repmgr/releases/tag/v5.5.1).
- **S28:** [repmgr — 12.1 Using a witness server (split-brain proof for two-node clusters)](https://repmgr.org/docs/current/repmgrd-witness-server.html).
- **S29:** [repmgr — 13.1 repmgrd configuration (`failover`, `promote_command`, `reconnect_attempts`, `primary_visibility_consensus`, pgbouncer fencing)](https://repmgr.org/docs/current/repmgrd-basic-configuration.html).
- **S30:** [repmgr LICENSE — GNU GPL v3](https://github.com/EnterpriseDB/repmgr/blob/master/LICENSE).
- **S31:** [pg_auto_failover — Architecture Basics (monitor/keeper, "Client-side HA", synchronous/`wait_primary`)](https://pg-auto-failover.readthedocs.io/en/main/), rolling `main`.
- **S32:** [pg_auto_failover documentation index — project funding/maintenance note](https://pg-auto-failover.readthedocs.io/en/main/).
- **S33:** [pg_auto_failover v2.2 release, 2025-04-03, PostgreSQL 17 support](https://github.com/hapostgres/pg_auto_failover/releases/tag/v2.2); [LICENSE — PostgreSQL Licence](https://github.com/hapostgres/pg_auto_failover/blob/main/LICENSE).
- **S34:** [Cloudera — Database Requirements, Cloudera Manager 7.13.1 (external DBs required; RDBMS HA support statement; PostgreSQL HA `preferredTestQuery`)](https://docs.cloudera.com/cloudera-manager/7.13.1/cloudera-manager-installation/topics/cdpdc-database-requirements.html).
- **S35:** [Cloudera — Enabling Postgres HA, CDP Private Cloud Base 7.1.9 (HAProxy with exactly one backend = primary)](https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cm-enable-postgres-ha.html).
- **S36:** [Cloudera — Configuring PostGres HA for the Cloudera Manager database, Cloudera Manager 7.13.1 (single "[postgres HA host]" in `com.cloudera.cmf.orm.hibernate.connection.url`)](https://docs.cloudera.com/cloudera-manager/7.13.1/cloudera-manager-installation/topics/cm-postgres-ha-configure.html).
- **S37:** [Cloudera — User impacts and limitations for Cloudera Manager in high availability mode, Cloudera Manager 7.13.2 (shared PostgreSQL, load-balancer failover window)](https://docs.cloudera.com/cloudera-manager/7.13.2/cloudera-manager-managing-clusters/topics/cm-ha-user-impact.html).
