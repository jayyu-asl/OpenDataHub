# Numeric envelopes

Classes: **F** frozen contract bound; **P** procedure frozen, value measured on the actual estate; **N** outside R1. Rules and roles are in [README.md](README.md).

## F — frozen now

| Id | Bound | Applies to | Authority |
| --- | --- | --- | --- |
| F-01 | Platform-issued leaf certificate: 30 days, renew at 2/3 lifetime, warn 7 days before expiry, fail closed at expiry | Management and endpoint identities | #26 |
| F-02 | Enrollment token: 60 minutes, single use, bound to inventory host name and SSH host fingerprint; expiry reissues, never extends | Agent enrollment | #26 |
| F-03 | Old-Agent/new-Manager compatibility window: at most 4 hours from the persisted transition start; only heartbeats and results for already-issued work inside it; no new mutation | Upgrade and rollback | #31 checkpoint |
| F-04 | Ranger policy poll 30 s; an authorization decision uses policy at most 5 minutes old; 5 minutes without a successful download raises a visible degraded state | Protected profile | #28 |
| F-05 | Ranger usersync every 15 minutes; SSSD group cache 5 minutes, so a group change takes effect within 15 minutes | Protected profile | #28 |
| F-06 | Revocation residual window: new logins and tickets refused immediately, already-issued credentials valid until expiry, published as ≤ 24 h; the renewable path is listed separately at ≤ 7 days | Protected profile | #28 |
| F-07 | Credential ceilings: Kerberos ticket life and the 7-day HDFS delegation-token ceiling are never overridden by the platform. **No platform cap and no platform-enforced timeout on job runtime**; DAG timeouts are the customer's Airflow policy | Batch workloads | #28, human correction |
| F-08 | Critical management audit: a new critical effect is refused when durable attributable evidence cannot be written. Native data-plane audit: visibility, backlog and alerts only, never a refusal promise and never a downstream copy as an enforcement point | Audit | #64 checkpoint |
| F-09 | NameNode takeover ≤ 60 s; ResourceManager takeover ≤ 60 s; NodeManager task rescheduling ≤ 5 min; Airflow orphan reconciliation ≤ 300 s plus one scheduling loop; Trino restart in place ≤ 10 min by operator; managed PostgreSQL new committed write through a surviving HAProxy ≤ 120 s | Component HA | #27, #54 |
| F-10 | Reference frontend switch fixture ≤ 15 min, reference fixture only — never a customer obligation or a platform SLA | Customer frontend | #54 |
| F-11 | Attempt and retry budgets: ApplicationMaster attempts 2; Spark task attempts 4; Airflow task retries 2 at 5-minute delay; orphan adoption interval 300 s | Batch path | #27 |
| F-12 | Concurrency: one Airflow pool (`default_spark`) admitting 4 concurrent Spark submissions unless a case declares otherwise; `maximum-am-resource-percent` bounds AMs | Batch path | #27 |
| F-13 | Three trials per quantitative bound with the same fixture; all three must meet it | All P rows | #31 checkpoint |
| F-14 | Every result names substrate tier and fault class; no result may assert a host, disk, switch or rack fault | All rows | PRD `ODH-ACC-003` |

## P — procedure frozen, value measured

| Id | Metric | Method and parameters | Producer | Gate |
| --- | --- | --- | --- | --- |
| P-01 | Batch duration | The correctness fixture plus the declared volume fixture, run through Airflow → Spark/YARN → Iceberg/HMS → Trino; wall time from submission to query-visible result at the driver's monotonic clock; three trials per cell | Acceptance execution | R1 completion |
| P-02 | Query-visible freshness | Time from committed Iceberg snapshot to a Trino result reflecting it, sampled at declared intervals under the volume fixture | Acceptance execution | R1 completion |
| P-03 | Concurrency and throughput | Declared row and byte volumes per interval, at the `default_spark` admission limit and one step above it, recording rejected, queued and completed work separately | Acceptance execution | R1 completion |
| P-04 | Erasure-coding reconstruction | Bytes and files reconstructed per unit time after a declared DataNode loss, from reconstruction start to healthy policy state, with correctness checked against the fixture | Acceptance execution | R1 completion |
| P-05 | Capacity envelope | Rows, bytes, partitions and files admitted per declared guest resource envelope before an admission or degradation threshold is crossed | Acceptance execution | R1 completion |
| P-06 | Mixed-load degradation | Batch completion, interactive tail latency and utilisation under isolated, concurrent, burst and fault load, reported per workload | Acceptance execution | R1 completion |
| P-07 | Audit retention, capacity and collection delay | Retention bounds, retained volume at the declared rate, and delay from native event to searchable record, for management and data-plane audit separately | Acceptance execution | R1 completion |
| P-08 | Shuffle-encryption cost | The same fixture with and without shuffle TLS, comparing duration and CPU, to state the cost rather than assume it | Acceptance execution | R1 completion |
| P-09 | HA bounds under load | F-09 and F-10 targets re-measured with the volume fixture under mixed load, including the compounded case, each sub-fault reported separately | Acceptance execution | R1 completion |
| P-10 | Guest resource envelope of each cell | vCPU, memory, disk and network actually provisioned per cell, recorded with the image identity, so every other P value has a denominator | Acceptance execution | Per run |

A P value is written into the [ledger](evidence-ledger.md) with its run identity. A P row with no run is `pending-owner`; it is never filled with a planning estimate.

### FIX-VOL declared parameter set

The volume fixture behind P-01 to P-09. These are declared inputs, not measured results; a run records which combination it used.

| Parameter | Declared values | Feeds |
| --- | --- | --- |
| Rows per partition | 10^4, 10^5, 10^6 | P-01, P-03, P-05 |
| Bytes per row | 200 B, 1 KiB | P-03, P-05 |
| Partitions per day and days retained | 24 partitions over 3 days; 1 partition over 30 days | P-01, P-02, P-05 |
| Target file size | 64 MiB, 256 MiB | P-01, P-04 |
| Submissions in flight | 1, 4, 5 | P-03, P-06 |
| Interactive query set | six queries: point lookup, range scan, group-by, join, top-N, full scan | P-02, P-06 |
| Trial wall-clock cap | 30 minutes per trial; 2 hours only for the 10^6-row configuration | P-01 |
| Reconstruction data set | 1 GiB and 10 GiB under `RS-3-2-1024k` | P-04 |
| Audit event rate | 100/s and 1000/s | P-07 |
| Measurement driver | external driver, monotonic clock, UTC correlation with native events | every P row |

The correctness fixture FIX-CORRECT is separate and fixed in [cases.md](cases.md); it never becomes a performance input.

## N — outside R1

| Item | Why |
| --- | --- |
| Customer SLA, response and repair times, staffing | 1.0 publication decision, and never a technical bound |
| Absolute performance or capacity certification, hardware scaling | Not vendor-certified; customer-side validation within a declared resource envelope |
| Physical host, disk, switch, rack and site failure | Not covered by this acceptance; customer-declared condition |
| Automatic Manager HA | Separate follow-up milestone per `ODH-PLAN-002` |
| Celery/RabbitMQ, remote workers, broker HA | First batch feature update before R2 |
| Streaming, discovery, migration, Doris, Ozone, TDE/KMS | R2–R6 allocations |
| Cross-cell and cross-OS inference | Each cell and OS major is its own evidence unit |
| Exactly-once or no-work-loss promises | Declared interruption and rerun semantics only |
