# R1 metastore and Ranger HA endpoints: how a client reaches a live instance

**Research date:** 2026-11-30 (environment clock). **Context:** [Establish how HMS and Ranger HA actually reaches clients, with and without a proxy](https://github.com/jayyu-asl/OpenDataHub/issues/42); required to amend [Choose the Batch Lakehouse & HA artifact, runtime, and OS baseline](https://github.com/jayyu-asl/OpenDataHub/issues/24) (decision #24).

## Scope and evidence standard

This is a public-primary-source, documentation study of **one question**: when Hive Metastore (HMS), Ranger Admin or a Trino coordinator is deployed as several Service Role Instances, *how does a client reach a live instance* — by itself, through a proxy/VIP, or only after an operator changes configuration. It is **not** a tested matrix: nothing was installed, deployed, failed over or timed; no failover detection interval, connection count or query outcome was observed.

Three labels are used throughout:

- **D (documented):** the behaviour, property or default appears in a primary page or a tagged source file.
- **L (documented limitation):** a primary source states a restriction, an exclusion, or the absence of a guarantee — including the case where a source is silent on a property the question depends on.
- **E (unverified):** no source examined establishes the point. E is not a prediction of failure; it marks what would need its own experiment or an upstream statement.

Release identities are taken as given from decision #24 and the sibling anchor assets, not re-derived here: HMS/Hive **4.2.1**, Trino **484**, Iceberg **1.12.0**, Ranger **2.9.0**, Airflow **3.4.0** with `apache-airflow-providers-apache-spark` **6.3.4**, Spark **4.1.4**, Hadoop **3.5.0**. Where a documentation page is version-pinned by tag, the tag is in the source URL; where only a rolling page exists, that is stated.

**A CDP statement is evidence about CDP, not about Trino 484 or Iceberg 1.12.0.** No CDP page examined names Trino or Iceberg; no Trino or Iceberg page examined names CDP. Every cross-vendor sentence below says which side it comes from.

**One premise of the ticket is corrected by the sources.** The ticket asks whether Trino 484's Hive connector takes "a single `hive.metastore.uri` or a list". At tag `484` the property is documented and implemented as a **comma-separated list with fallback**, so the answer is "a list", not "a single value" (§4). The conclusion therefore does not rest on a proxy for Trino→HMS.

## 1. What Cloudera documents for Hive Metastore HA in CDP Private Cloud Base

CDP Private Cloud Base documents HMS HA as **client-side selection across a list**, not as a load-balanced endpoint. The page "Configuring HMS for high availability" states:

> "Multiple HMS instances run in active/active mode. The HMS client, such as HiveServer or Spark, selects an instance from the list in the `hive.metastore.uris` property according to the `hive.metastore.uri.selection` property. The default value is `RANDOM`: the client picks an HMS instance at random, and if that instance is down, it picks another instance from the list at random. If you set `hive.metastore.uri.selection` to `SEQUENTIAL`, the client picks the first valid instance in the list and uses the next instance as the designated replacement." [S1]

The procedure is: add a second Metastore role in Cloudera Manager, start it, and verify that "The `hive.metastore.uris` property is updated automatically" in `hive-site.xml`; `hive.metastore.uri.selection` is set through the Hive service advanced-configuration safety valve. [S1]

- **D:** CDP's HMS HA mechanism is the client's own list of Thrift URIs plus a selection policy; no load balancer, VIP, DNS re-point or proxy appears anywhere on that page. [S1]
- **D:** the endpoints CDP names as HMS clients are "HiveServer or Spark" — Trino is not named. [S1]
- **L:** the page does not state how quickly a client notices a dead instance, nor what happens to an in-flight operation on the failed instance. [S1]

CDP documents a load balancer for **HiveServer2** (a different service: "HiveServer HA does not automatically fail and retry long-running Hive queries") [S2]. That page is not evidence about HMS and is recorded only to keep the two apart.

## 2. What Cloudera documents for Ranger Admin HA in CDP Private Cloud Base

CDP documents **two** parallel Ranger Admin HA mechanisms, and only one of them needs a proxy.

**(a) Multiple Ranger Admin role instances — client-side list.** "Configure Ranger Admin High Availability" adds a backup Ranger Admin role and then states:

> "Requests are distributed to the multiple Ranger Admin instances in a round-robin fashion."
> "If a connection is refused (indicating a failure), requests automatically reroute to the alternate Ranger Admin instance. However, you must manually switch to the alternate Ranger Admin Web UI."
> "For all services that have the Ranger plugin enabled, the value of the `ranger.plugin.<service>.policy.rest.url` property changes to `http://<RANGER-ADMIN-1>:6080,http://<RANGER-ADMIN-2>:6080`." [S3]

**(b) Load-balancer front end — proxy.** "Configure Ranger Admin High Availability with a Load Balancer" tells the operator to "Configure an external load balancer to use with Ranger HA", add the backup role, then "Update the Ranger Load Balancer Address property (`ranger.externalurl`) with the load balancer host URL and port", verify a `HTTP/<loadbalancer-hostname>@EXAMPLE.COM` principal, and restart dependent services. [S4]

- **D:** the multi-instance path is a first-class documented CDP path in which the *plugin's* policy-download endpoint becomes a comma-separated list — i.e. CDP itself relies on Ranger-plugin client-side multi-URL failover, with no proxy. [S3]
- **D:** the load-balancer path exists and is documented for the Ranger *external URL* / Web UI, configured through `ranger.externalurl`. [S4]
- **L:** neither page states plugin refresh latency, the number of retries, or what a plugin does when its policy cache is empty and every URL is down. [S3, S4]

## 3. Hive 4.2 clients: `hive.metastore.uris` is a list, and reconnection cycles it

Hive's metastore administration page (which states it "applies only to the Metastore in Hive 3.0 and later releases") gives the client parameter as:

> Client | `metastore.thrift.uris` / Hive 2 name `hive.metastore.uris` | format `thrift://<HOST>:<PORT>[, thrift://<HOST>:<PORT>...]` | "You can provide multiple servers in a comma separate list." [S5]

and, under High Availability:

> "The Metastore service is stateless. … If you are running multiple Metastore services you can put all their URIs into your client's `metastore.thrift.uris` value and then set `metastore.thrift.uri.selection` … to `RANDOM` or `SEQUENTIAL`. `RANDOM` will cause your client to randomly select one of the servers in the list, while `SEQUENTIAL` will cause it to start at the beginning of the list and attempt to connect to each server in order." [S5]

The 4.2.1 tag confirms the same knobs and their defaults: `THRIFT_URIS` ("URIs Used by metastore client to connect to remote metastore"), `THRIFT_URI_SELECTION` default `RANDOM` with the values `RANDOM`/`SEQUENTIAL`, `THRIFT_CONNECTION_RETRIES` (3, "Number of retries while opening a connection to metastore"), `THRIFT_FAILURE_RETRIES` (1, "Number of retries upon failure of Thrift metastore calls"), `CLIENT_SOCKET_TIMEOUT` (600 s), `CLIENT_CONNECTION_TIMEOUT` (600 s). [S6] The user configuration page records the same public names, including `hive.metastore.client.socket.timeout` ("`20` in Hive 0.7 through 0.13.1; `600` in Hive 0.14.0 and later") and `hive.metastore.uri.selection` ("Added In: Hive 3.0.0"). [S7]

How the client actually behaves, from the tagged source:

- **Connect:** `open()` loops `for (int attempt = 0; !isConnected && attempt < retries; ++attempt) { for (URI store : metastoreUris) { … } }`, i.e. every configured URI is tried in order (after an initial shuffle when selection is `RANDOM`). [S8]
- **Reconnect:** `reconnect()` closes the transport and, when selection is `RANDOM`, calls `promoteRandomMetaStoreURI()` ("Swaps the first element of the metastoreUris array with a random element from the remainder of the array") before re-opening — so a reconnect normally lands on a *different* instance than the one that just died. [S8]
- **Per-call retry:** `RetryingMetaStoreClient` retries a failed call up to `metastore.failure.retries` (default 1) with `metastore.client.connect.retry.delay` between attempts, and only for transport failures: the code comment is "Metastore client needs retry for only TTransportException"; methods annotated `RetrySemantics.CannotRetry` are not retried at all. Its log line is "MetaStoreClient lost connection. Attempting to reconnect (*i* of *N*) after *X*s." [S9]

- **D:** multiple HMS endpoints in one string, with `RANDOM`/`SEQUENTIAL` selection, are documented Hive client behaviour and exist in the 4.2.1 sources. [S5, S6, S7, S8]
- **D:** recovery is at *connection* level (open/reconnect + one retry per call), not a query-level replay; non-idempotent calls annotated `CannotRetry` are surfaced to the caller. [S9]
- **L:** no Hive page states the behaviour for a metastore that *hangs* rather than refuses. The only documented bound is the 600 s default client socket timeout; the retry then depends on the failure surfacing as a `TTransportException`. [S6, S7, S9]
- **E:** whether a specific hung-HMS scenario produces a transport exception before the 600 s timeout, and how long a client therefore stalls, is not documented anywhere examined.

## 4. Trino 484: `hive.metastore.uri` is a list, with fallback and per-URI backoff

The Trino 484 metastore page documents the property as a list, not a single value:

> "`hive.metastore.uri` — The URIs of the Hive metastore to connect to using the Thrift protocol. If a comma-separated list of URIs is provided, the first URI is used by default, and the rest of the URIs are fallback metastores. This property is required. Example: `thrift://192.0.2.3:9083` or `thrift://192.0.2.3:9083,thrift://192.0.2.4:9083`" [S10]

The same page documents the retry envelope for metastore requests: `hive.metastore.thrift.client.connect-timeout` 10 s, `read-timeout` 10 s, `max-retries` 9, `backoff-scale-factor` 2.0, `min-backoff-delay` 1 s, `max-backoff-delay` 1 s, `max-retry-time` 30 s. [S10]

At tag `484` the implementation matches the page:

- `StaticMetastoreConfig` binds `@Config("hive.metastore.uri")` with `@ConfigDescription("Hive metastore URIs (comma separated)")` and stores a `List<URI>`. [S11]
- `StaticTokenAwareMetastoreClientFactory.createMetastoreClient` carries the comment "As per Hive HA metastore behavior, return the first metastore in the list of available metastores (i.e. the default metastore) if a connection can be made, else try another of the metastores at random, until either a connection succeeds or there are no more fallback metastores", sorts candidates by a per-URI `Backoff` (min 50 ms, max 60 s, doubling on failure and reset on success), and throws `"Failed connecting to Hive metastore: " + addresses` only when every URI has failed. [S12]

- **D:** Trino 484's Hive connector (and the Iceberg connector's `hive_metastore` catalog, which is configured from the same general Thrift properties) accepts a comma-separated endpoint list, prefers the first, and falls back to the others. [S10, S11, S12]
- **D:** a hung metastore is bounded per request by the documented 10 s read timeout and the 30 s / 9-retry envelope, not by an unbounded wait. [S10]
- **L:** Trino documents no coordinator-side or metastore-side "HA" beyond this list behaviour; the page says nothing about migrating in-flight queries between coordinators, which is outside this asset's scope. [S10]
- **E:** whether the documented fallback ever *retries the same table operation* against a second URI in a way that is safe for Iceberg commits is not stated; the retry driver re-creates a client per attempt (§4 code), which is a code fact, but its effect on a partially-completed write is untested.

## 5. Iceberg 1.12.0 `HiveCatalog`: inherits the Hive client, documents neither the list nor failover

- **D:** Iceberg documents that the Hive catalog's `uri` may be omitted, in which case the catalog uses Spark's own metastore configuration: "`spark.sql.catalog.hive_prod.uri = thrift://metastore-host:port` / `# omit uri to use the same URI as Spark: hive.metastore.uris in hive-site.xml`", and the property table describes `uri` as "Hive metastore URL for hive typed catalog". [S13]
- **D (code):** `HiveCatalog.initialize` copies the catalog property into the Hive client configuration verbatim — `if (properties.containsKey(CatalogProperties.URI)) { this.conf.set(HiveConf.ConfVars.METASTOREURIS.varname, properties.get(CatalogProperties.URI)); }` — and `HiveClientPool` builds clients through Hive's own retrying proxy: `RetryingMetaStoreClient.getProxy(...)`, with the comment "Do not allow retry by default as we rely on RetryingHiveClient"; `isConnectionException` additionally treats a `MetaException` carrying `"Got exception: org.apache.thrift.transport.TTransportException"` as a connection failure. [S14, S15]
- **L:** no Iceberg 1.12.0 page examined states that the `uri`/`hive.metastore.uris` value may be a comma-separated list, or that the Hive catalog fails over between metastores. The documented spelling is singular ("the same URI as Spark"). [S13]
- **L:** Iceberg's documented commit retry is tied to *conflict*, not to metastore availability: reliability documentation says "If the atomic swap fails because another writer has committed, the failed writer retries by writing a new metadata tree based on the new current table state" [S16], and the commit loop in the 1.12.0 source is `.onlyRetryOn(CommitFailedException.class)` [S17]. The table properties `commit.retry.num-retries` (4, "Number of times to retry a commit before failing") and `commit.status-check.*` ("Number of times to check whether a commit succeeded after a connection is lost before failing due to an unknown commit state") are documented as table behaviour properties, without saying which catalog implementations or which failure classes they cover. [S18]
- **E (interpretation):** since the retry predicate is `CommitFailedException` and a metastore outage surfaces as a transport/`MetaException` instead, an unavailable metastore during a Hive-catalog commit is **not** covered by Iceberg's commit-retry budget; the operation fails to the caller. This is read from code, not from an Iceberg statement, and is not tested.
- **E:** whether Iceberg's `commit.status-check` path is reachable for a Hive-catalog commit at all is not documented; the properties are described generically. [S18]

Net: Iceberg gains multi-endpoint behaviour only by inheriting the Hive client library, with Hive's default `metastore.failure.retries` of 1; it gains no documented statement, and no commit-level replay. [S6, S13, S14, S15, S17]

## 6. Ranger 2.9.0 plugins: multiple policy-download URLs, and a policy cache that outlives the Admin endpoint

- **D:** `RangerAdminRESTClient.init` reads `propertyPrefix + ".policy.rest.url"`, and the base class `RangerRESTClient` splits that string: `configuredURLs = StringUtil.getURLs(mUrl)`, seeding the active index randomly (`setLastKnownActiveUrlIndex((new Random()).nextInt(getConfiguredURLs().size()))`). [S19, S20]
- **D:** every request method (`get`, `post`, `put`, `delete`) loops over `configuredURLs` starting at `lastKnownActiveUrlIndex`, advancing on failure, and `shouldRetry` logs "Failed to communicate with Ranger Admin. URL: …" per attempt and, only after the last URL, "Failed to communicate with all Ranger Admin's URL's : [ … ]" before rethrowing — with `maxRetryAttempts`/`retryIntervalMs` retry passes controlled by plugin properties. [S20]
- **D:** the plugin survives the Admin endpoint being down by keeping its last policy set: `PolicyRefresher` catches the refresh exception and logs "failed to refresh policies. Will continue to use last known version of policies (*N*)", returning null so the existing policies stay in force. [S21]
- **D (Trino side):** Trino 484's own Ranger access-control page configures the plugin through `ranger.plugin.config.resource` (a comma-separated list of plugin configuration files) and shows `ranger.plugin.trino.policy.rest.url` with the description "MANDATORY: a comma separated list of URLs to Apache Ranger instances in a deployment". [S22]
- **L:** no page examined states the *authorization* outcome when a plugin has never successfully downloaded policies (empty cache) and all URLs are down — i.e. whether the result is deny-all or something else. [S21]
- **E:** the exact staleness window (poll interval plus retry passes, and whether a failing refresh delays the next poll) is property-driven and not stated as a bound on any page examined.

## 7. Airflow 3.4.0: the Spark path holds no metastore or Ranger endpoint

- **D:** the Spark Submit connection type carries host ("it can be `local`, `yarn` or an URL"), port, YARN queue, deploy mode, Spark binary, Kubernetes namespace and Spark standalone REST scheme/port — no Hive metastore URI and no Ranger URL. [S23]
- **D:** where Spark's HMS endpoint does come from is Spark's client configuration, not Airflow: "Configuration of Hive is done by placing your `hive-site.xml`, `core-site.xml` (for security configuration), and `hdfs-site.xml` (for HDFS configuration) file in `conf/`." [S24]
- **D:** the Airflow **Hive** provider (not part of the R1 pin) is the component that holds a metastore endpoint of its own: connection type `hive_metastore`, default `metastore_default`, "Host (optional) — The host of your Hive Metastore node. It is possible to specify multiple hosts as a comma-separated list." [S25]
- **L:** nothing examined documents a Ranger endpoint in Airflow's Spark or Hive provider configuration; Ranger enforcement for Spark is a cluster-side plugin deployment, and no Spark 4.1.0 page examined names a Ranger endpoint. [S23, S24]
- **E:** whether the Spark 4.1.4 client on the Airflow host, reading a given `hive-site.xml`, resolves and fails over exactly as the Hive 4.2.1 client library does is untested here; the mechanism is the Hive client's (§3), shipped inside Spark.

So: for the R1 submission path, endpoint continuity for HMS is *inherited by Spark's Hive client from the submission host's `hive-site.xml`* — automatic at the client level, but only for the instances that file lists. Airflow's own held endpoint (Spark master / YARN) is single-valued, and switching it is an operator action.

## Per-client endpoint continuity

Legend: **client** = continuity provided by the client itself (automatic, given an endpoint list); **proxy** = requires a load balancer/VIP/DNS re-point (the artefact R1 excludes); **manual** = only operator reconfiguration or restart provides continuity.

| Client (R1 version) | Endpoint it holds | Documented mechanism | Continuity |
| --- | --- | --- | --- |
| Hive 4.2.1 metastore client library (used by HiveServer2, Spark's Hive client) | `hive.metastore.uris` (list) + `hive.metastore.uri.selection` | `RANDOM`/`SEQUENTIAL` selection; connect loops all URIs; reconnect promotes another URI; one retry per call on `TTransportException` [S5, S6, S8, S9] | **client** |
| Spark 4.1.4 SQL (Hive client inside Spark) | `hive-site.xml` on the submitting host | Hive client configuration placed in `conf/`; the list semantics are the Hive client's [S24, S5] | **client** (for the listed instances; the file is static config) |
| Trino 484 Hive connector, and the Iceberg connector's `hive_metastore` catalog | `hive.metastore.uri` — comma-separated list | First URI preferred, remaining URIs are fallbacks; per-URI exponential backoff; 10 s connect/read timeouts, 9 retries / 30 s per request [S10, S11, S12] | **client** |
| Iceberg 1.12.0 `HiveCatalog` | `uri`, or `hive.metastore.uris` from `hive-site.xml` when `uri` is omitted | Inherits the Hive client's selection and reconnect; Iceberg documents neither the list nor failover; commit retries cover `CommitFailedException` only [S13, S14, S15, S16, S17, S18] | **client, by inheritance only — undocumented, thin retries (E)** |
| Ranger 2.9.0 plugin (incl. Trino 484's `ranger` access-control plugin) | `ranger.plugin.<service>.policy.rest.url` — comma-separated list | Requests walk the configured URLs from a random active index, retry passes, then fail; last known policy set stays in force [S19, S20, S21, S22] | **client** (policy download); no continuity guarantee for first-ever download (E) |
| Airflow 3.4.0 Spark submit path (`apache-airflow-providers-apache-spark` 6.3.4) | none for HMS/Ranger — only Spark master/YARN | Airflow holds host/port/queue/deploy-mode; HMS endpoint is read by Spark from the submission host's `hive-site.xml` [S23, S24] | **client** for the inherited HMS endpoint; **manual** for the endpoint Airflow does hold |
| Airflow Hive provider (not in the R1 pin) | `metastore_default` connection host | "It is possible to specify multiple hosts as a comma-separated list" [S25] | **client** |

Reading of the table (interpretation, no proxy admitted): on the documented evidence, **no HMS client and no Ranger policy download in the R1 stack requires a proxy/VIP for endpoint continuity**; each one accepts a list of endpoints and fails over by itself, subject to the retry/caching caveats above. The only place CDP documents a proxy is the Ranger *external URL / Web UI* path (`ranger.externalurl`), which sits beside — not instead of — the documented multi-instance path [S3, S4]. What no source establishes is how *fast* any of these fail over, or how a partially-completed write behaves across a failover.

## Contradictions

- **Ticket premise vs Trino 484.** The ticket asks whether Trino 484 takes "a single `hive.metastore.uri` or a list". Both the 484 documentation and the 484 sources say list-with-fallback [S10, S11, S12]. Not a contradiction inside the evidence; a correction to the premise. The same sentence is present in older versioned docs (Trino 423/435/444 pages returned by `source_check`), so it is not a recent addition.
- **Two CDP Ranger HA pages.** One documents client-side multi-URL failover with no proxy [S3]; the other documents an external load balancer and `ranger.externalurl` [S4]. They are not mutually exclusive, but a reader who finds only the load-balancer page would wrongly conclude a proxy is mandatory. Both were retrieved on the research date; neither says the other is deprecated.
- **Hive `RANDOM` vs "first valid" wording.** Hive's page says `RANDOM` "randomly select[s] one of the servers" and `SEQUENTIAL` "start[s] at the beginning of the list and attempt[s] to connect to each server in order" [S5]; CDP's page describes `SEQUENTIAL` as picking "the first valid instance in the list and uses the next instance as the designated replacement" [S1]. The 4.2.1 source shows both readings collapsed into one loop over all URIs, ordered by the (possibly shuffled) array [S8]. Recorded rather than resolved: no page states whether a *failed later* URI is retried before a healthy earlier one on the next attempt.

## Unestablished

1. Failover *timing* for any client here — detection, reconnect and request retry durations are property-driven, and no page states a bound.
2. Behaviour of an in-flight, partially-completed HMS write across a client reconnect: no Hive, Trino or Iceberg page examined describes it.
3. Whether a hung (as opposed to refusing) metastore reliably surfaces as a transport failure within the 600 s Hive socket timeout, and what a caller sees meanwhile.
4. Iceberg `HiveCatalog` commit behaviour when the metastore is unavailable: no Iceberg statement; the code-level reading (commit retries gated on `CommitFailedException`) is E.
5. Iceberg's acknowledgement, anywhere, that `uri`/`hive.metastore.uris` may hold several endpoints — the documented spelling is singular.
6. Ranger plugin authorisation result when *no* policy has ever been downloaded and all configured Admin URLs are down.
7. Any CDP statement about Trino or Iceberg endpoint behaviour — CDP names HiveServer and Spark as HMS clients [S1] and does not mention either project.
8. Trino coordinator endpoint continuity (client→coordinator) — not researched in this asset; the ticket asks about metastore and Ranger endpoints.
9. Which Hive documentation channel "latest" resolves to at the research date; the metastore page is version-agnostic ("Hive 3.0 and later") [S5] and the 4.2.1-specific defaults were therefore taken from the `rel/release-4.2.1` tag instead [S6].

## Sources

All retrieved on 2026-11-30. Tagged sources are pinned by release tag; rolling pages are marked.

- **S1:** [Configuring HMS for high availability — CDP Private Cloud Base](https://docs.cloudera.com/cdp-private-cloud-base/latest/hive-metastore/topics/hive-hms-ha-configuration.html) — client-side `hive.metastore.uris` + `hive.metastore.uri.selection`; no proxy. (Rolling `latest` channel.)
- **S2:** [Configuring HiveServer high availability using a load balancer — CDP Private Cloud Base](https://docs.cloudera.com/cdp-private-cloud-base/latest/configuring-apache-hive/topics/hive-ha-loadbalancer.html) — HS2, not HMS; kept only to separate the two.
- **S3:** [Configure Ranger Admin High Availability — CDP Private Cloud Base](https://docs.cloudera.com/cdp-private-cloud-base/latest/security-ranger-configuring-advanced/topics/security-ranger-configuring-admin-ha.html) — multi-instance path; plugin `policy.rest.url` becomes a comma-separated list.
- **S4:** [Configure Ranger Admin High Availability with a Load Balancer — CDP Private Cloud Base](https://docs.cloudera.com/cdp-private-cloud-base/latest/security-ranger-configuring-advanced/topics/security-ranger-configuring-admin-ha-load-balancer.html) — external load balancer; `ranger.externalurl`.
- **S5:** [Apache Hive — Metastore 3.0 and later administration](https://hive.apache.org/docs/latest/admin/adminmanual-metastore-3-0-administration/) — `hive.metastore.uris` comma-separated format; High Availability section (`RANDOM`/`SEQUENTIAL`). (Rolling `latest` channel.)
- **S6:** [`MetastoreConf.java` @ `rel/release-4.2.1`](https://github.com/apache/hive/blob/rel/release-4.2.1/standalone-metastore/metastore-common/src/main/java/org/apache/hadoop/hive/metastore/conf/MetastoreConf.java) — `THRIFT_URIS`, `THRIFT_URI_SELECTION`, `THRIFT_CONNECTION_RETRIES` 3, `THRIFT_FAILURE_RETRIES` 1, socket/connection timeouts 600 s.
- **S7:** [Apache Hive — Configuration Properties](https://hive.apache.org/docs/latest/user/configuration-properties/) — `hive.metastore.uri.selection` (RANDOM, added 3.0.0), `hive.metastore.client.socket.timeout` 600 s, `hive.metastore.connect.retries` 3. (Rolling `latest` channel.)
- **S8:** [`ThriftHiveMetaStoreClient.java` @ `rel/release-4.2.1`](https://github.com/apache/hive/blob/rel/release-4.2.1/standalone-metastore/metastore-client/src/main/java/org/apache/hadoop/hive/metastore/client/ThriftHiveMetaStoreClient.java) — connect loop over all URIs; `reconnect()` with `promoteRandomMetaStoreURI()`.
- **S9:** [`RetryingMetaStoreClient.java` @ `rel/release-4.2.1`](https://github.com/apache/hive/blob/rel/release-4.2.1/standalone-metastore/metastore-client/src/main/java/org/apache/hadoop/hive/metastore/RetryingMetaStoreClient.java) — retry on `TTransportException` only; `CannotRetry` methods; reconnect log line.
- **S10:** [Trino 484 — Metastores](https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/object-storage/metastores.md) — `hive.metastore.uri` as comma-separated list with fallback; retry/timeout properties.
- **S11:** [`StaticMetastoreConfig.java` @ `484`](https://github.com/trinodb/trino/blob/484/plugin/trino-hive/src/main/java/io/trino/plugin/hive/metastore/thrift/StaticMetastoreConfig.java) — `List<URI>` bound to `hive.metastore.uri`, "Hive metastore URIs (comma separated)".
- **S12:** [`StaticTokenAwareMetastoreClientFactory.java` @ `484`](https://github.com/trinodb/trino/blob/484/plugin/trino-hive/src/main/java/io/trino/plugin/hive/metastore/thrift/StaticTokenAwareMetastoreClientFactory.java) — first-preferred/fallback comment; per-URI backoff; failure message when all URIs fail.
- **S13:** [Iceberg 1.12.0 — Spark configuration](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/docs/docs/spark-configuration.md) — `...uri = thrift://metastore-host:port`; "omit uri to use the same URI as Spark: hive.metastore.uris in hive-site.xml".
- **S14:** [`HiveCatalog.java` @ `apache-iceberg-1.12.0`](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/hive-metastore/src/main/java/org/apache/iceberg/hive/HiveCatalog.java) — catalog `uri` copied into `hive.metastore.uris` verbatim.
- **S15:** [`HiveClientPool.java` @ `apache-iceberg-1.12.0`](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/hive-metastore/src/main/java/org/apache/iceberg/hive/HiveClientPool.java) — clients built via `RetryingMetaStoreClient.getProxy`; "Do not allow retry by default as we rely on RetryingHiveClient"; connection-exception classification.
- **S16:** [Iceberg 1.12.0 — Reliability](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/docs/docs/reliability.md) — commit retry described for a conflicting commit.
- **S17:** [`SnapshotProducer.java` @ `apache-iceberg-1.12.0`](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/core/src/main/java/org/apache/iceberg/SnapshotProducer.java) — `.onlyRetryOn(CommitFailedException.class)` on the commit loop.
- **S18:** [Iceberg 1.12.0 — Configuration](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/docs/docs/configuration.md) — `commit.retry.num-retries` 4; `commit.status-check.*`; described as table behaviour properties.
- **S19:** [`RangerAdminRESTClient.java` @ `release-ranger-2.9.0`](https://github.com/apache/ranger/blob/release-ranger-2.9.0/agents-common/src/main/java/org/apache/ranger/admin/client/RangerAdminRESTClient.java) — reads `propertyPrefix + ".policy.rest.url"`.
- **S20:** [`RangerRESTClient.java` @ `release-ranger-2.9.0`](https://github.com/apache/ranger/blob/release-ranger-2.9.0/agents-common/src/main/java/org/apache/ranger/plugin/util/RangerRESTClient.java) — `StringUtil.getURLs`, random active index, per-URL failover, "Failed to communicate with all Ranger Admin's URL's".
- **S21:** [`PolicyRefresher.java` @ `release-ranger-2.9.0`](https://github.com/apache/ranger/blob/release-ranger-2.9.0/agents-common/src/main/java/org/apache/ranger/plugin/util/PolicyRefresher.java) — "failed to refresh policies. Will continue to use last known version of policies (*N*)".
- **S22:** [Trino 484 — Ranger access control](https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/security/ranger-access-control.md) — `ranger.plugin.config.resource` comma list; `ranger.plugin.trino.policy.rest.url` described as "a comma separated list of URLs to Apache Ranger instances".
- **S23:** [Apache Spark Submit connection — apache-airflow-providers-apache-spark](https://airflow.apache.org/docs/apache-airflow-providers-apache-spark/stable/connections/spark-submit.html) — host/port/queue/deploy mode/binary/REST fields only. (Rolling stable docs.)
- **S24:** [Spark 4.1.0 — Hive Tables](https://spark.apache.org/docs/4.1.0/sql-data-sources-hive-tables.html) — "Configuration of Hive is done by placing your `hive-site.xml` … in `conf/`".
- **S25:** [Hive Metastore connection — apache-airflow-providers-apache-hive](https://airflow.apache.org/docs/apache-airflow-providers-apache-hive/stable/connections/hive_metastore.html) — `metastore_default`; host "possible to specify multiple hosts as a comma-separated list". (Rolling stable docs; provider not in the R1 pin.)

Deprioritised: Cloudera community articles and a vendor "Live Ranger" guide that describe the same comma-separated plugin URL pattern (not primary for CDP or Ranger); HDP 2.x / CDH 5 documentation (superseded lines); a Chinese-language blog post paraphrasing `HiveMetastoreHook._find_valid_host` (secondary; the official Airflow connection page was used instead); an ASF mailing-list thread about Ranger behaviour when the Admin server is temporarily unavailable (user report, not a project statement — its claim about first-download behaviour is therefore in the unestablished list, not the findings).

## What the documented facts do and do not establish

Interpretation, no recommendation:

- **Established:** every HMS client and the Ranger policy-download path in the R1 stack accepts several endpoints and fails over without a proxy — Hive 4.2.1 by documentation and source, Trino 484 by documentation and source, Ranger 2.9.0 by source and by CDP's own HA procedure, Iceberg 1.12.0 by inheritance only.
- **Established:** CDP's own HMS HA procedure is the client-side list, and CDP's own Ranger HA procedure has a no-proxy variant; the load-balancer page is an alternative, not a prerequisite.
- **Not established:** any failover timing, any statement about partially-completed writes across a failover, any Iceberg-level statement about the list or about commit survival, and any CDP statement covering Trino or Iceberg. None of this certifies the R1 combination (HMS 4.2.1 + Trino 484 + Iceberg 1.12.0 + Ranger 2.9.0) — it is documentation evidence about each client separately.
