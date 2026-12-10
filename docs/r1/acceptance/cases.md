# Case inventory

R1 evidence cases for the internal milestone. Every case runs at R1 on both OS floors, and the 1.0 publication gate repeats the runs on the 1.0 artifacts. Every row is a plan until a [ledger](evidence-ledger.md) run exists.

Columns: **Controls** are the selected data-plane controls, management minimum always on. **Blocker** names what Stage 2 lacks today: `estate` (needs T1 guests), `+HV` (needs a hypervisor runbook by the acceptance environment provider), `+KDC` (needs a customer-operated reference KDC).

## Fixtures

**FIX-CORRECT** — the single correctness fixture, hand-computable. Partition key is the UTC event date; a two-key dimension maps A and B to groups. Day 1: valid quantities A=2, B=3, plus one byte-identical duplicate of A. Day 2: A=5 at exactly 00:00:00Z, A=7 and B=11, plus a malformed quantity and an unmatched dimension key. Expected: day 1 detail rows 2 with groups A=2, B=3; day 2 detail rows 3 with groups A=12, B=11; exact sorted projected rows and group results, not totals. The duplicate is ignored by input event ID and both rejected rows are accounted; this specifies no generic deduplication or business transformation. Partial-failure variant: stop after the day-2 detail commit and before the day-2 aggregate commit, expect new detail, no day-2 aggregate, day 1 unchanged, workflow incomplete; resume through the declared retry procedure and rerun with an explicit partition target, expecting identical data. Claim scope is single-table effects; exactly one snapshot commit and cross-table atomicity are not asserted. Lost acknowledgement and empty input are separate runs, never inferred from an empty overwrite.

**FIX-VOL** — the parameterised volume fixture. Parameters are declared per run in the ledger: rows and bytes per partition, partitions per day, file count and average file size, days retained, submission concurrency, and the interactive query set. It is not a shipped business workload. Its parameters are inputs to P-01 to P-06 and P-09.

## Core cells

| Case | Anchor | Controls | Fixture | Native observation | Pass condition | Blocker |
| --- | --- | --- | --- | --- | --- | --- |
| CORE-9P | EL9, external PostgreSQL 16 | management minimum only | FIX-CORRECT + FIX-VOL | Real Airflow → Spark/YARN → Iceberg/HMS → Trino execution; management SQL contract against the real engine | Exact oracle match in both runs; contract passes; no data-plane identity or HA claim inferred | estate |
| CORE-9M | EL9, external MySQL 8.4 | management minimum only | same | same, against MySQL | same | estate |
| CORE-8P | EL8, external PostgreSQL 16 | management minimum only | same | same, on the EL8 stack | same, with EL8 FreeIPA 4.9.13 available for the identity cases | estate |
| CORE-8M | EL8, external MySQL 8.4 | management minimum only | same | same | same | estate |

## Security cases

| Case | Anchor | Controls | Fixture | Native observation | Pass condition | Blocker |
| --- | --- | --- | --- | --- | --- | --- |
| SEC-T9 | EL9, external PostgreSQL | TLS only | FIX-CORRECT | Peer identity and transport on each claimed link; managed and data links enumerated | Claimed links verified, wrong trust and wrong peer identity refused, no silent plaintext fallback, unprotected links disclosed, batch path still correct | estate |
| SEC-K9 | EL9, external PostgreSQL | Kerberos only, managed FreeIPA, no Ranger | FIX-CORRECT | Cluster Kerberos, role and client principals, worker effective identity, native denials | Working cluster Kerberos; actual admission and denial by native authority; no protection claim for unencrypted links | estate |
| SEC-R9 | EL9, external PostgreSQL | Kerberos + TLS + Ranger on managed FreeIPA 4.13.4 | FIX-CORRECT | Ranger policy decision plus native authorization, query and worker context, persisted native audit | Working Kerberos before Ranger install/enable; allow and deny at each declared entry point; initiating and effective identity recorded; no row filtering or masking claim beyond what is proved | estate |
| SEC-R8 | EL8, external PostgreSQL | Kerberos + TLS + Ranger on managed FreeIPA 4.9.13 | FIX-CORRECT | same, on the EL8 identity stack | same, on its own build; EL9 results never reused | estate |
| SEC-RX9 | EL9, external PostgreSQL | Kerberos + TLS + Ranger, customer-operated MIT KDC, customer-provisioned POSIX accounts and explicit group mapping | FIX-CORRECT | Service principals, effective mappings, authorized and denied access | Complete unambiguous mapping admits the workload; missing or ambiguous mapping, stale or untrusted credentials and privilege fallback denied; no FreeIPA installation, no LDAP-only or AD trust claim | estate +KDC |
| SEC-REFUSE | Reuse CORE-9P and SEC-R9 | none and managed FreeIPA | minimal batch | Ranger install or enable attempted without working cluster Kerberos, both at initial deployment and as a later enablement | Ranger has no effect and no authorization claim before Kerberos works; reachability alone insufficient | estate |
| SEC-CHANGE | EL9, external PostgreSQL | approved forward Base → Protected activation | FIX-CORRECT | Existing catalog authority and data preserved; interruption and resume; refusal of unsafe disablement | Controlled forward change completes, preserves data and authority, re-observes before resuming, and refuses a downgrade path | estate |

## Availability and database cases

| Case | Anchor | Controls | Fixture | Native observation | Pass condition | Blocker |
| --- | --- | --- | --- | --- | --- | --- |
| HA-H9 | EL9, external PostgreSQL, three guests | HDFS/YARN native HA, no data-plane security | FIX-VOL under mixed load | NameNode and ResourceManager election, stale-writer and leader fencing, JournalNode and ZooKeeper quorum, DataNode/NodeManager state, worker probes | F-09 bounds met in three trials; fencing proved; no blanket continuity or exactly-once claim; interrupted work declared and rerun per F-11 | estate +HV |
| HA-C9 | EL9, managed PostgreSQL HA reference, three guests | validated overlap of Kerberos + TLS + Ranger with selected component HA, FreeIPA replicas, eligible HMS/Ranger endpoints, Airflow schedulers, single-active Manager | FIX-CORRECT + FIX-VOL | Client failover and renewal, new connections, reconciled work, explicit interruption versus retry, stale native and management owner excluded | Each announced behaviour proved independently; no re-enabling of a stale owner; LocalExecutor reconciliation not claimed as task migration | estate +HV |
| DB-S9 | EL9 | platform-managed single PostgreSQL 16 | management contract | Independently started and recovered management state | Startup and recovery without Manager; no HA claim | estate |
| DB-H9 | EL9, three guests | managed PostgreSQL HA: Patroni, three-member etcd, two HAProxy, watchdog | writes under load | Quorum, watchdog, strict synchronous writes, sole writer, committed write through surviving HAProxy, ambiguous result handling | F-09 bound met in three trials; ambiguous commit handled per declared rule; customer DNS/VIP/proxy declared as a customer dependency | estate +HV |

## Recovery, upgrade and delivery cases

| Case | Anchor | Controls | Fixture | Native observation | Pass condition | Blocker |
| --- | --- | --- | --- | --- | --- | --- |
| REC-M | both management SQL engines where state is affected | independent management recovery | FIX-CORRECT pre-state | Recovery with Manager, HDFS, YARN and monitoring unavailable; trust, key, database and state materials; live effects and fences reconciled before mutations | Recovery completes from offline materials; missing, stale or corrupt material and uncertain authority refuse affected changes | estate |
| UPG-A | EL9, external PostgreSQL | explicitly verified old-Agent/new-Manager pairing | persisted transition state | Heartbeats and already-issued results inside F-03; expiry, restart and reconnect across expiry; unsupported pair; attempted mutation inside the window | Inside the window only heartbeat and issued results; at or after expiry, or unknown pair, compatibility use rejected and reconciled; contract tests use a controlled clock and integration uses the persisted clock | estate |
| DELIV-OFF | EL9 and EL8 | signed offline bundle, separate OS and ODH repositories, outbound denied | signed subset plus a damaged subset | Package install, runtime provenance of the actual driver and executors, missing or mismatched artifact refusal, media revision validation | Install completes with no outbound access; planted wrong or mismatched material is refused; actual runtime identity recorded; a subset claiming to be the full distribution refused | estate |
| TWO-CL | two guests, EL9 | independent deployments, no shared Manager | FIX-CORRECT minimal | Cross-cluster targeting and monitoring scope, denied cross-scope action, cluster-scoped export | Actions and monitoring reach only the addressed cluster; cross-scope action denied; no physical isolation inferred | estate |
| TRINO-A | EL9 cluster with an existing Trino | bounded adoption and offboarding | declared catalogue and query set | Adoption of an existing coordinator, control transfer, partial transfer, offboarding handover, rejection case | Admitted operations reconcile query results; partial transfer recovers to a declared control owner; offboarding leaves the customer in control; out-of-scope adoption rejected | estate |

## Storage, audit and privilege cases

| Case | Anchor | Controls | Fixture | Native observation | Pass condition | Blocker |
| --- | --- | --- | --- | --- | --- | --- |
| EC-R32 | EL9, declared EC-enabled shape | replication and `RS-3-2-1024k` coexisting per directory | declared large-file data set plus FIX-CORRECT | Policy state, eligible DataNodes, block and parity health, degraded reads and writes, reconstruction progress and correctness | Full-stripe preflight; replicated paths still replicated; degraded reads and writes behave as declared and are recorded, not assumed; reconstruction completes and data reconciles; no in-place policy conversion | estate +HV |
| EC-R63 | EL9, declared shape with at least nine eligible DataNodes | `RS-6-3-1024k` | same | same, at the wider stripe | Same conditions; rack-level tolerance is not claimed | estate |
| AUD-M | EL9 | management audit at its declared buffer limit | management operations under load | Durable write failure, buffer exhaustion, in-flight disposition, refusal before native effect | Critical effects refused without durable attributable evidence; in-flight disposition documented; no console-only refusal accepted as gating | estate |
| AUD-D | EL9 | native data-plane audit | direct native requests and a failing sink | Native audit sources, spool and backlog visibility, alerts, recovery and disclosed loss, denial presence | Declared native sources reachable and searchable; backlog and loss visible with alerts; denials not filtered; no downstream copy claimed as an enforcement point | estate |
| PRIV-A | EL9 | The manager's list installation privileges | none | Executed as the real manager identity: allowed operations succeed; Agent-only and unapproved actions attempted through the manager refused | Only admitted installation effects occur; refusals mutate no protected state | estate |
| PRIV-B | EL9 | The agent's list installation and routine privileges | none | Executed as the real agent identity: allowed installation and role actions succeed; management-plane action, undeclared account, wrong unit, wrong role, wrong argument, unapproved native action, wrong owner or mount, unapproved bundle all refused | Only admitted effects occur; a removed entry refuses with the missing command named and no partial effect; nothing widens after a refusal or a timeout | estate |
| ACCT | EL9 and EL8 | accounts, homes, mounts | none | Missing account with a required home vs existing account with a missing home; UID/GID conflict; previously owned path; mount absent; mount dropped after enrollment with the pathname present | Home created only for a newly created account; existing account reused untouched; conflicts and missing homes reported not repaired; affected changes refused without writing onto the root filesystem; independent operations continue | estate +HV |

## Case counts

Twenty-seven cases: four core cells, seven security, four availability and database, five recovery, upgrade and delivery, seven storage, audit and privilege cases. All twenty-seven run at R1 on both OS floors, and `DELIV-OFF` and `ACCT` contribute a row per floor because neither floor's result stands for the other. The 1.0 publication gate re-runs every row on the 1.0 artifacts, on both floors.
