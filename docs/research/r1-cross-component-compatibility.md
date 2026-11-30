# R1 cross-component compatibility seams

**Research date:** 2026-11-30 (environment clock). **Context:** [Establish the cross-component compatibility facts that pin the R1 version matrix](https://github.com/jayyu-asl/OpenDataHub/issues/40); required by [Choose the Batch Lakehouse & HA artifact, runtime, and OS baseline](https://github.com/jayyu-asl/OpenDataHub/issues/24) (decision #24).

## Scope and evidence standard

This is a public-primary-source, documentation study of the *seams where the candidate release lines clash* — **not a tested compatibility matrix**. Nothing was downloaded, installed, deployed or executed; no artifact digest, classpath or runtime behaviour was observed. Every claim below is either a quotation from a primary page/tagged source retrieved on the research date, or explicitly labelled as an inference.

Three labels are used throughout:

- **D (documented):** a capability, version band or compatibility statement appears in an upstream primary source.
- **L (documented limitation):** an upstream source states a restriction, an exclusion, or the absence of a guarantee.
- **E (unverified):** the pairing is not established by any source examined. E is not a prediction of failure; it marks a combination that would need its own experiment or a vendor statement before it could be promised.

D never implies verified operation inside OpenDataHub, and a shared version number is never treated as evidence of support. Release identities (Spark 4.1.x / 4.2.x / 4.3.0, Iceberg 1.12.0, Airflow 3.4.0, Trino 484, HMS 4.2.1 / 4.1.0, Ranger 2.9.0, Hadoop 3.5.0, ZooKeeper 3.10) are taken as given by the ticket and the sibling R1 anchor assets; they are **not re-derived here**. Those sibling assets (`r1-batch-stack-anchors.md`, `r1-service-anchors.md`) were not present in this worktree at authoring time, so no wording is attributed to them.

No version is chosen here, and no pairing below is recommended. Where the documented facts narrow the space, that is stated as arithmetic over sources and labelled as interpretation.

## 1. Spark Java bands and the Iceberg 1.12.0 Spark pairing

| Line | Documented Java/Python band | Label |
| --- | --- | --- |
| Spark 4.1.0 | "Spark runs on Java 17/21, Scala 2.13, Python 3.10+, and R 3.5+ (Deprecated)." Java 21 is inside the documented band. [S1] | D |
| Spark 4.2.0 | "Spark runs on Java 17/21/25, Scala 2.13, Python 3.10+, and R 4.0+ (Deprecated). Java 25 prior to version 25.0.3 support is deprecated as of Spark 4.2.0." [S2] | D |
| Spark 4.3.0 | "Spark runs on Java 17/21/25, Scala 2.13, Python 3.11+, and R 4.0+ (Deprecated)." Python 3.10 is no longer listed; 4.3.0 is the version offered on the download page at the research date. [S3, S4] | D |

So Java 21 is documented for every candidate Spark line, and Java 25 appears only from 4.2.0 onward. Spark's own versioning policy states that "Within a major line, all **x.y.z** releases share API compatibility", that feature (x.y.0) releases bring "No third-party dependency upgrades … by default" and "No behavior or semantic changes", and that the project tries "to guarantee both source compatibility and binary compatibility between releases". [S5] *(Interpretation: this is a Spark-side API/ABI statement, not an Iceberg support statement.)*

**Iceberg 1.12.0 publishes Spark runtimes for 3.5, 4.0 and 4.1 only.** The release announcement lists the downloadable runtime jars as `1.12.0 Spark 4.1_with Scala 2.13`, `4.0_with Scala 2.13`, `3.5_with Scala 2.12`, `3.5_with Scala 2.13` (plus Flink and bundles) — there is no Spark 4.2 or 4.3 jar. [S7, S8] The Iceberg "Engine Support" lifecycle table lists Spark **3.5 (Maintained, latest 1.12.0), 4.0 (Maintained, latest 1.12.0), 4.1 (Maintained, latest 1.12.0)** and contains **no 4.2 row at all** — not beta, not deprecated. [S9] The tagged 1.12.0 source confirms the same three-line scope in its build manifest (`spark35 = "3.5.9"`, `spark40 = "4.0.4"`, `spark41 = "4.1.3"`) [S10], and the tagged `settings.gradle` builds `spark-3.5`, `spark-4.0` and `spark-4.1` modules. [S12]

**But the tagged 1.12.0 tree does contain a Spark 4.2 module and a 4.2 default.** `gradle/libs.versions.toml` at tag `apache-iceberg-1.12.0` declares `spark42 = "4.2.0"`, `gradle.properties` at the same tag declares `systemProp.defaultSparkVersions=4.2` and `systemProp.knownSparkVersions=3.5,4.0,4.1,4.2`, and `settings.gradle` conditionally includes `iceberg-spark-runtime-4.2_2.13`. [S10, S11, S12] **Published artifacts do not follow the source tree:** the Maven Central directory for `org/apache/iceberg/iceberg-spark-runtime-4.2_2.13` returns HTTP 404, while `iceberg-spark-runtime-4.1_2.13` contains `1.11.0` and `1.12.0`. [S13, S14]

- **D:** Iceberg 1.12.0's documented Spark support is 3.5, 4.0 and 4.1; its runtime artifact for Spark 4.1 is `iceberg-spark-runtime-4.1_2.13:1.12.0`, built against Spark 4.1.3. [S7, S8, S9, S10, S13]
- **L:** there is no Iceberg 1.12.0 artifact, lifecycle entry or documented statement for Spark 4.2 or 4.3; Iceberg's own rule is that "each new version that introduces backwards incompatible upgrade has its dedicated integration codebase and release artifacts", and "the runtime jar is the only addition to the classpath needed" — i.e. version matching is by engine minor line, not by claim. [S7, S9]
- **E:** running `iceberg-spark-runtime-4.1_2.13:1.12.0` (built for 4.1.3) on *other* Spark 4.1.x patch releases. No Iceberg statement covers 4.1.0–4.1.2 or 4.1.4; the argument that it holds rests only on Spark's within-major-line API/ABI policy. [S5, S9, S10]
- **E:** any Iceberg 1.12.0 + Spark 4.3.0 pairing. Nothing in either project documents it, and no 4.3 artifact exists.

## 2. Airflow 3.4.0's Spark provider: the `pyspark-client>=4.0.0` floor

**Airflow 3.4.0 itself.** The release notes heading is "Airflow 3.4.0 (2026-11-06)", and the line requires "Python 3.11 or newer". [S15]

**The provider floor.** The provider documentation (Release **6.3.5**, the stable docs at the research date) lists `pyspark-client` `>=4.0.0` as a mandatory requirement, `pyspark` `>=4.0.0` only as the optional `pyspark` extra, and a minimum Airflow version of `2.11.0`. [S16] The floor originates in provider **6.0.0** (Release Date 2026-03-28), whose breaking-change note reads: "The `pyspark` package is no longer included by default, so only the spark-connect connection will works by default. If you want to keep using other spark connection types you must install the airflow spark provider with the `pyspark` extra" and "The minimum pyspark and spark-connect version is now 4.0.0". [S17]

**The version Airflow 3.4.0 actually tests is higher than the floor.** `constraints-3.4.0/constraints-3.11.txt` — a file "automatically generated on 2026-11-06" — pins `apache-airflow-providers-apache-spark==6.3.4` **and `pyspark-client==4.3.0`**. [S18] So in an Airflow 3.4.0 environment the Spark Connect client library is the Spark **4.3.0** client, regardless of the `>=4.0.0` floor in the provider metadata.

**Documented submission/execution modes** (all four are distinct paths, not interchangeable):

- `SparkSubmitOperator` "uses the `spark-submit` script that takes care of setting up the classpath with Spark and its dependencies, and can support different cluster managers and deploy modes", driven by the "Spark Connection" (`spark-default`); in `--deploy-mode cluster` it persists the driver identifier to the task state store so a retry reconnects instead of resubmitting. [S19]
- `PySparkOperator` "Launches applications on a Apache Spark Connect server or directly in a standalone mode" and needs a "SparkConnect Connection" (`sc://`). [S19]
- `SparkSqlOperator` "requires that the `spark-sql` script is in the PATH"; `SparkPipelinesOperator` requires "the `spark-pipelines` CLI available". [S19]

**Against a Spark 3.5 cluster:**

- **L:** with `pyspark` no longer installed by default, the provider's default working path is Spark Connect, and its Connect client is pinned at 4.3.0 by Airflow 3.4.0's constraints. Apache Spark documents Connect usage by matching versions — "install PySpark with `pip install pyspark-client==4.1.0`" for a 4.1.0 server — and its only forward/backward statement is about the *server* being upgradable: "applications can be forward-compatible, as long as the server-side RPC definitions are designed to be backwards compatible". A 4.3.0 client against a 3.5 server is a newer-client/older-server pairing that no Spark page in scope documents. [S6, S16, S17, S18]
- **E:** the `SparkSubmitOperator` path against a Spark 3.5-on-YARN cluster. Submission is by the `spark-submit` binary on `PATH`, so cluster execution is not itself bound to 4.x — but the operator needs the `pyspark` extra (`pyspark>=4.0.0`), which installs a Spark 4 client toolchain into the Airflow environment, and no source defines which `spark-submit`/cluster version mixture Airflow supports. [S16, S17, S19]

**Against Spark 4.1 or 4.2:**

- **E** for both, for the same reason in the opposite direction: the constrained Connect client is 4.3.0 while the servers would be 4.1.x or 4.2.x. Only a Spark **4.3.0** server has an exactly matching client version in the Airflow 3.4.0 constraint set. [S18]
- **D:** nothing in the Spark provider docs, changelog or Airflow release notes examined names any supported Spark server version range at all — the only stated version facts are the 4.0.0 floor and the 4.0.0 `spark-connect` minimum. [S16, S17]

## 3. Trino 484 against Hive Metastore 4.2.1 and 4.1.0

Trino 484 is dated 15 Oct 2026 in its release notes. [S20]

- **D — no metastore version range exists in the documentation.** The Hive connector "requires a Hive metastore service (HMS), or a compatible implementation of the Hive metastore, such as AWS Glue"; the requirement list states no version numbers. [S21] The shared metastore configuration page likewise documents properties, TLS and Kerberos but no supported-version window. [S22]
- **D — the only numeric metastore statement is a 3.x conditional:** "When connecting to a Hive metastore version 3.x, the Hive connector supports reading from and writing to insert-only and ACID tables, with full support for partitioning and bucketing." HMS 4.x is not mentioned anywhere in the Trino 484 Hive connector page; neither 4.1.0 nor 4.2.1 appears there. [S21]
- **D — HiveCatalog expectations in the Iceberg connector.** "The Hive metastore catalog is the default implementation"; the connector requires network access to storage plus "Access to a Hive metastore service (HMS), an AWS Glue catalog, a JDBC catalog, a REST catalog, a Nessie server, or a Snowflake catalog". Hive-lock commits are on by default (`iceberg.hive-catalog.locking-enabled` default `true`). [S23, S22]
- **D — 4.1.0 is mentioned only as a JIRA-availability threshold.** The doc's lock-disabling warning requires HIVE-26882 ("Requires version 2.3.10, 4.0.0-beta-1 or later") and, for MySQL/MariaDB metastores, HIVE-28121 ("Requires version 2.3.10, 4.1.0, 4.0.1 or later"). These are conditions on *disabling* locking, not a compatibility statement. 4.2.1 is named nowhere. [S22]
- **D — Iceberg table-format support in Trino 484 is Trino's own:** "The connector supports Apache Iceberg table spec versions 1 and 2. Support for format version 3 is experimental", with data in Parquet (default), ORC or Avro. [S23] Trino 484 builds its connector against `dep.iceberg.version` = 1.12.0 — the same Iceberg library version as the candidate Iceberg line, but as a *library dependency of Trino's own implementation*, not as evidence that Trino adopts Iceberg 1.12.0's engine matrix. [S24, S23]
- **L:** there is no documented statement that Trino 484's Hive or Iceberg connector is supported, certified or excluded against HMS 4.2.1 or HMS 4.1.0; the Hive connector's ACID statement is scoped to "3.x". [S21]
- **E:** both Trino-to-HMS-4.2.1 pairings, and the Trino-to-HMS-4.1.0 pairing beyond the HIVE-28121 note. Thrift-level and Hive-lock behaviour, plus HMS schema expectations, would need their own experiment.
- **E (interpretation):** Iceberg's own HiveCatalog guidance — "HiveCatalog integration supports Hive 2.3.10 or 3.1.3 or later" — is a numeric-range statement from Iceberg 1.12.0 that does *not* name HMS 4.x; reading "or later" as covering 4.2.1 is an inference from the wording, not a documented Iceberg statement. [S25]

## 4. Ranger 2.9.0's Trino plugin (SPI 451) against Trino 484

- **D — the plugin artifact is built against SPI 451.** Ranger's `release-ranger-2.9.0` root POM declares `<trino.version>451</trino.version>`, and `plugin-trino/pom.xml` takes `io.trino:trino-spi` at `${trino.version}`. [S26, S27] Ranger 2.9.0 does publish a binary: `downloads.apache.org/ranger/2.9.0/plugins/trino/ranger-2.9.0-trino-plugin.tar.gz`, dated 2026-08-05. [S28]
- **L — Trino's own guarantee forbids the assumption.** Trino 484: "Full compatibility is only guaranteed when using the same Trino version used for the plugin build and the deployment, and therefore using the same version is recommended", with the illustration that "a Trino plugin compiled for Trino 470 may not work with older or newer versions of Trino such as Trino 430 or Trino 490", and "There are no runtime checks for SPI compatibility by default, and it is up to the plugin author to verify compatibility using runtime testing." [S29, S30] A 451-built plugin on a 484 server sits 33 releases past its build target and is explicitly outside the guaranteed window; failure is silent at load time.
- **D — Trino 484 documents a different, in-tree route.** Trino 484's "Ranger access control" page configures `access-control.name=ranger` from Trino's own plugin set and requires only "Apache Ranger 2.5.0 and greater include the required Trino service definition", plus an audit store. [S31] The documented Ranger-side requirement is therefore a *Ranger server* version, not a Ranger-shipped Trino plugin version.
- **D — no newer Ranger release exists at the research date.** "Latest release: Apache Ranger 2.9.0 (August 8, 2026)"; the table lists 2.9.0 / 2.8.0 / 2.7.0 / 2.6.0 / 2.5.0 with no 2.9.x patch; the page states "Each 2.x line has had a single release so far; fixes ship in the next minor version rather than in patch releases", and "The `master` branch builds version `3.0.0-SNAPSHOT`" (unreleased). [S32] Maven Central's newest `ranger-trino-plugin` is likewise 2.9.0. [S33]
- **D — Ranger's 2.9.0 release notes document no Trino version range.** The only Trino items are TagSync processing of Atlas notifications for Trino entities (RANGER-5522) and a ranger-docker auth fix (RANGER-5712); nothing about plugin/Trino version compatibility. [S34]
- **E:** whether the 451-built plugin *loads and functions* on Trino 484 is untested here and undocumented upstream. The documented route on 484 is Trino's own `ranger` access-control plugin with a Ranger server ≥ 2.5.0. [S29, S30, S31]

## 5. Hadoop 3.5.0's Java position, and Hive 4.2.1 on a Hadoop 3.5 cluster

**A Java 21 server runtime is excluded by the documented wording, not merely unlisted.** The Hadoop 3.5.0 release overview states: "This is the first Hadoop release with full support for Java 17. On the server side, Java 17 is required. On the client side, Java 17 and Java 21 are supported." [S35] The project's Java-versions page repeats it: "Apache Hadoop 3.5 and above: server side requires JDK17, client side supports JDK17 and JDK21." [S36] Java 21 appears *only* on the client side; the server side is stated as a requirement on 17. *(Interpretation: no page says "Java 21 is unsupported on the server", but the affirmative requirement of 17 server-side, with 21 named only for clients, is the documented position — a Java 21 HDFS/YARN server daemon is outside it.)*

**Hive's own Java requirement is the opposite direction.** Hive 4.2.x "introduces support for JDK 21 and requires it as the minimum supported Java version" (4.2.0 note; 4.2.1 is a bugfix on the same line). Hive 4.1.0 "adds JDK 17 support". [S37]

**Hive's stated Hadoop partner is 3.4.1, not 3.5.0.** Both Hive 4.1.0 and Hive 4.2.0/4.2.1 release notes say the release "works with Hadoop 3.4.1, Tez 0.10.5". [S37]

- **D:** Hadoop 3.5.0 server side requires Java 17; client side supports Java 17 and 21. [S35, S36]
- **D:** Hive 4.2.x requires Java 21 as a minimum; Hive 4.1.0 adds Java 17 support. [S37]
- **L:** no Hive release note names Hadoop 3.5.0; no Hadoop page names Hive 4.2.1. Hive 4.2.1-on-Hadoop-3.5.0 is therefore undocumented in both directions. [S35, S37]
- **D (protocol layer, not a support statement):** Hadoop's compatibility policy requires that "Hadoop's wire protocols MUST also be forward compatible across minor releases within a major version", with "Client-Server compatibility MUST be maintained so as to allow users to continue using older clients even after upgrading the server (cluster) to a later version (or vice versa)", and that end-user applications "work unmodified and without recompilation when used with any Apache Hadoop cluster within the same major release as the original build target". [S38]
- **E (interpretation):** reading S38 as covering Hive 4.2.1's bundled Hadoop 3.4.1 client libraries against Hadoop 3.5.0 servers. The policy addresses Hadoop's own protocols and ABI, not Hive's use of Hadoop internals, and Hive's own tested partner remains 3.4.1. [S37, S38]
- **E (interpretation, platform-level):** Hive 4.2.x (Java 21 minimum) and Hadoop's server side (Java 17 required) cannot share one JVM band; HS2/HMS would have to run on 21 as Hadoop *clients* while HDFS/YARN daemons run 17 — a split-JVM layout derived from S35 and S37, not stated by either project. Hive 4.1.0 (Java 17) is the Hive line whose Java floor coincides with Hadoop's server requirement. [S35, S36, S37]

## 6. ZooKeeper 3.8.6 client against a 3.10 server

- **D — the bundled client version.** Hadoop's `rel/release-3.5.0` `hadoop-project/pom.xml` declares `<zookeeper.version>3.8.6</zookeeper.version>` and `<curator.version>5.2.0</curator.version>`. [S39]
- **D — the server versions in view.** ZooKeeper "3.10.0 is our current release, and 3.9.7 our latest stable release", with 3.8.8 offered as "maintenance"; the project "supports two release branches at a time" and decommissions the previous stable within roughly six months. 3.10.0 is announced on 25 Nov 2026 and 3.8.8 on 2 Nov 2026 — so the 3.8 branch was still shipping bugfixes at the research date. [S40, S41]
- **D — Java position of 3.10.0:** "ZooKeeper 3.10.0 drops support for JDK 8 and 11. It requires Java 17 or greater (JDK 17 LTS, JDK 21 LTS, JDK 25 LTS - other Java versions are not supported)." [S42]
- **L — no client/server compatibility statement is published for the 3.10 line.** ZooKeeper's announcements carry an explicit compatibility sentence for earlier minors — "ZooKeeper clients from 3.5.x onwards are fully compatible with 3.9.x servers" (3.9.0) and "…fully compatible with 3.8.x servers" (3.8.0), each with the reciprocal client note — but the 3.10.0 announcement lists features and fixes only, with no equivalent sentence. [S41] `source_check` on the claim that ZooKeeper documents cross-minor wire-protocol compatibility returned **missing-evidence**. The only compatibility-intent wording located was the API javadoc of `org.apache.zookeeper.compat.ProtocolManager` ("wire protocol should be backward and forward compatible between minor versions. However, there are several cases that it's different due to Jute's limitations"), which could not be re-fetched — the documented javadoc path returned HTTP 404 — so it is not relied on. [S43]
- **D (adjacent, not a compatibility claim):** the 3.10.0 release notes include ZOOKEEPER-4814 "Protocol desynchronization after Connect for (some) old clients", i.e. server-side handling of old clients was still being fixed at 3.10.0, and ZOOKEEPER-4944 "Cache zookeeper dists for end to end compatibility tests". [S44]
- **E:** a 3.8.6 client against a 3.10.0 server. It spans two minor lines with no published statement either way; the pattern of the 3.6 → 3.9 announcements suggests intent, and nothing documents an exclusion. [S41, S44]

## 7. Hive 4.1.0 versus 4.2.1 post-release fixes

- **D — 4.2.1 is a security bugfix release; 4.1.0 has no successor.** Hive's downloads page: "24 August 2026: release 4.2.1 available — This is a bugfix release that addresses three security vulnerabilities in Hive Metastore direct-SQL partition paths, HiveServer2 SAML bearer-token authentication, and Avro SerDe schema URL handling. This release works with Hadoop 3.4.1, Tez 0.10.5." The same page records 4.2.0 (23 November 2025) and 4.1.0 (31 July 2025) and lists **no 4.1.1 or any 4.1.x patch**. [S37]
- **D — the distribution directories agree.** `archive.apache.org/dist/hive/` contains `hive-4.1.0/` (dated 2025-07-30) and `hive-standalone-metastore-4.1.0/` but no `hive-4.1.1/`; `downloads.apache.org/hive/` serves only `hive-4.2.0/`, `hive-4.2.1/`, `hive-standalone-metastore-4.2.0/` and `hive-standalone-metastore-4.2.1/` (plus a 3.0.0 standalone metastore). [S45, S46]
- **L:** the three vulnerabilities fixed in 4.2.1 (HIVE-29622, HIVE-29653, HIVE-29671) have no published 4.1.x fix, so Hive 4.1.0 does not carry them. [S37]
- **D (silence, not a statement):** the downloads page carries explicit End-of-Life notices for the 3.x and 2.x lines but **no** EOL notice for 4.1.x, and 4.1.0 is no longer on the current download server. [S37, S46]

## Unestablished pairings

Each of these is E — no source examined documents the combination, and none documents an exclusion either:

1. Iceberg 1.12.0 Spark runtime on Spark 4.2.x or 4.3.x (no artifact, no lifecycle row).
2. Iceberg 1.12.0 `iceberg-spark-runtime-4.1_2.13:1.12.0` on Spark 4.1.x patch releases other than the 4.1.3 build baseline.
3. Airflow 3.4.0's Spark provider (constraint-pinned Connect client 4.3.0) against a Spark 3.5, 4.1 or 4.2 cluster, in either the Spark Connect or the `spark-submit` mode.
4. Trino 484 Hive connector against HMS 4.2.1 and against HMS 4.1.0.
5. Trino 484 Iceberg connector (HiveCatalog) against HMS 4.2.1 and against HMS 4.1.0, including the lock-on-by-default path.
6. Ranger 2.9.0's 451-built Trino plugin loaded into Trino 484.
7. Hive 4.2.1 (Java 21 minimum, Hadoop 3.4.1 partner) on a Hadoop 3.5.0 cluster.
8. Hive 4.1.0 on a Hadoop 3.5.0 cluster (same gap; Java 17 floor matches Hadoop's server requirement, but no source names the pair).
9. A ZooKeeper 3.8.6 client (as bundled by Hadoop 3.5.0) against a ZooKeeper 3.10.0 server.
10. Trino 484's Iceberg connector reading tables whose `format-version` is 3 (documented as *experimental* only) — a limitation rather than a gap, listed because it bounds shared-table claims.

## What the documented facts constrain (no version chosen)

Stated only as arithmetic over the sources above, and labelled interpretation:

- **Iceberg caps the Spark line at 4.1.** Iceberg 1.12.0 publishes and lists Spark 3.5/4.0/4.1 and nothing newer, so any pin that relies on Iceberg 1.12.0 runtimes and also wants Spark 4.2 or 4.3 has no documented footing. [S8, S9, S14]
- **Airflow's constraint set pulls the Connect client to 4.3.0.** An Airflow 3.4.0 environment installs `pyspark-client==4.3.0`, which matches only a Spark 4.3.0 server exactly, while Iceberg 1.12.0 stops at Spark 4.1 — so no single Spark line is simultaneously the exact Airflow client version and an Iceberg-supported runtime. [S18, S9]
- **The Java bands do not overlap into one platform JVM.** Hadoop's server side requires 17 and names 21 only for clients; Hive 4.2.x requires 21 minimum; Trino 484 requires Java 25 (established in the sibling service/anchors work, not re-derived here); ZooKeeper 3.10.0 accepts 17/21/25 only. [S35, S36, S37, S42]
- **Every Trino/Ranger/HMS seam here is undocumented rather than excluded.** Trino states no HMS version window, Ranger states no Trino window, and Trino's plugin guarantee explicitly disclaims cross-version compatibility — so these must be narrowed by explicit experiment or an upstream statement, not by version arithmetic. [S21, S22, S29, S30, S32]

## Sources

All sources retrieved on 2026-11-30. Tagged sources are pinned by release tag; rolling pages are marked.

- **S1:** [Spark 4.1.0 overview](https://spark.apache.org/docs/4.1.0/) — Java/Python band for the 4.1 line.
- **S2:** [Spark 4.2.0 overview](https://spark.apache.org/docs/4.2.0/) — Java/Python band; Java 25 deprecation wording.
- **S3:** [Spark 4.3.0 overview](https://spark.apache.org/docs/4.3.0/) — Java/Python band; Python 3.11+.
- **S4:** [Spark downloads](https://spark.apache.org/downloads.html) — 4.3.0 is the offered release at the research date.
- **S5:** [Spark versioning policy](https://spark.apache.org/versioning-policy.html) — within-major-line API/ABI compatibility; feature-release dependency rules.
- **S6:** [Spark 4.1.0 Spark Connect overview](https://spark.apache.org/docs/4.1.0/spark-connect-overview.html) — `pyspark-client` version matched to server; forward-compatibility wording.
- **S7:** [Iceberg 1.12.0 release announcement](https://iceberg.apache.org/blog/apache-iceberg-1.12.0-release/) — release content; Spark 4.0/4.1-specific work.
- **S8:** [Iceberg releases/downloads](https://iceberg.apache.org/releases/) — 1.12.0 released September 29, 2026; runtime jar list (3.5, 4.0, 4.1 only).
- **S9:** [Iceberg engine support and lifecycle status](https://iceberg.apache.org/multi-engine-support/) — Maintained rows 3.5/4.0/4.1 at 1.12.0; no 4.2 row; per-engine-version artifact rule.
- **S10:** [Iceberg `gradle/libs.versions.toml` @ `apache-iceberg-1.12.0`](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/gradle/libs.versions.toml) — `spark35 = 3.5.9`, `spark40 = 4.0.4`, `spark41 = 4.1.3`, `spark42 = 4.2.0`.
- **S11:** [Iceberg `gradle.properties` @ `apache-iceberg-1.12.0`](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/gradle.properties) — `defaultSparkVersions=4.2`; `knownSparkVersions=3.5,4.0,4.1,4.2`.
- **S12:** [Iceberg `settings.gradle` @ `apache-iceberg-1.12.0`](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/settings.gradle) — conditional 4.2 module alongside 3.5/4.0/4.1.
- **S13:** [Maven Central `iceberg-spark-runtime-4.1_2.13`](https://repo.maven.apache.org/maven2/org/apache/iceberg/iceberg-spark-runtime-4.1_2.13/) — dir listing shows 1.11.0 and 1.12.0.
- **S14:** [Maven Central `iceberg-spark-runtime-4.2_2.13`](https://repo.maven.apache.org/maven2/org/apache/iceberg/iceberg-spark-runtime-4.2_2.13/) — HTTP 404: no published 4.2 runtime artifact.
- **S15:** [Airflow 3.4.0 release notes](https://airflow.apache.org/docs/apache-airflow/3.4.0/release_notes.html) — "Airflow 3.4.0 (2026-11-06)"; Python 3.11 requirement.
- **S16:** [apache-airflow-providers-apache-spark, stable docs (Release 6.3.5)](https://airflow.apache.org/docs/apache-airflow-providers-apache-spark/stable/) — `pyspark-client>=4.0.0`; `pyspark` extra `>=4.0.0`; minimum Airflow 2.11.0.
- **S17:** [Spark provider changelog](https://airflow.apache.org/docs/apache-airflow-providers-apache-spark/stable/changelog.html) — 6.0.0 (2026-03-28) breaking change: pyspark optional, spark-connect default, minimum 4.0.0.
- **S18:** [Airflow `constraints-3.4.0/constraints-3.11.txt`](https://raw.githubusercontent.com/apache/airflow/constraints-3.4.0/constraints-3.11.txt) — generated 2026-11-06; pins `apache-airflow-providers-apache-spark==6.3.4` and `pyspark-client==4.3.0`.
- **S19:** [Spark provider operators](https://airflow.apache.org/docs/apache-airflow-providers-apache-spark/stable/operators.html) — `spark-submit`, Spark Connect, `spark-sql`, `spark-pipelines` paths; durable-execution note.
- **S20:** [Trino 484 release notes](https://trino.io/docs/current/release/release-484.html) — "Release 484 (15 Oct 2026)".
- **S21:** [Trino 484 Hive connector](https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/connector/hive.md) — HMS requirement without versions; "Hive metastore version 3.x" ACID statement.
- **S22:** [Trino 484 metastore configuration](https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/object-storage/metastores.md) — `iceberg.hive-catalog.locking-enabled` default true; HIVE-26882 / HIVE-28121 version thresholds (2.3.10, 4.0.0-beta-1, 4.0.1, 4.1.0).
- **S23:** [Trino 484 Iceberg connector](https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/connector/iceberg.md) — v1/v2 supported, v3 experimental; Hive metastore catalog is the default.
- **S24:** [Trino 484 root POM](https://github.com/trinodb/trino/blob/484/pom.xml) — `<dep.iceberg.version>1.12.0</dep.iceberg.version>`.
- **S25:** [Iceberg 1.12.0 Hive integration doc](https://github.com/apache/iceberg/blob/apache-iceberg-1.12.0/docs/docs/hive.md) — "HiveCatalog integration supports Hive 2.3.10 or 3.1.3 or later."
- **S26:** [Ranger `release-ranger-2.9.0` root POM](https://github.com/apache/ranger/blob/release-ranger-2.9.0/pom.xml) — `<trino.version>451</trino.version>`.
- **S27:** [Ranger `plugin-trino/pom.xml` @ `release-ranger-2.9.0`](https://github.com/apache/ranger/blob/release-ranger-2.9.0/plugin-trino/pom.xml) — `io.trino:trino-spi` at `${trino.version}`.
- **S28:** [Ranger 2.9.0 Trino plugin artifact directory](https://downloads.apache.org/ranger/2.9.0/plugins/trino/) — `ranger-2.9.0-trino-plugin.tar.gz`, 2026-08-05.
- **S29:** [Trino 484 plugins page](https://trino.io/docs/current/installation/plugins.html) — "Full compatibility is only guaranteed when using the same Trino version used for the plugin build and the deployment".
- **S30:** [Trino 484 SPI overview](https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/develop/spi-overview.md) — "may change with every Trino release"; "no runtime checks for SPI compatibility by default"; 470/430/490 example.
- **S31:** [Trino 484 Ranger access control](https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/security/ranger-access-control.md) — `access-control.name=ranger`; "Apache Ranger 2.5.0 and greater include the required Trino service definition".
- **S32:** [Ranger releases index](https://apache.github.io/ranger/release-notes/) — latest 2.9.0 (2026-08-08); single release per 2.x line; master is 3.0.0-SNAPSHOT.
- **S33:** [Maven Central `ranger-trino-plugin` directory](https://repo.maven.apache.org/maven2/org/apache/ranger/ranger-trino-plugin/) — newest published 2.9.0 (2026-08-05).
- **S34:** [Ranger 2.9.0 release notes](https://apache.github.io/ranger/release-notes/2.9.0/) — Trino items limited to TagSync and a docker auth fix.
- **S35:** [Apache Hadoop 3.5.0 overview](https://hadoop.apache.org/docs/r3.5.0/) — "On the server side, Java 17 is required. On the client side, Java 17 and Java 21 are supported."
- **S36:** [Hadoop Java Versions (wiki, updated 2026)](https://cwiki.apache.org/confluence/spaces/HADOOP/pages/100827883/Hadoop+Java+Versions) — "Hadoop 3.5 and above: server side requires JDK17, client side supports JDK17 and JDK21."
- **S37:** [Hive downloads/news](https://hive.apache.org/general/downloads/) — 4.2.1 (2026-08-24 security bugfix, Hadoop 3.4.1/Tez 0.10.5), 4.2.0 (JDK 21 minimum), 4.1.0 (2025-07-31, JDK 17, Hadoop 3.4.1/Tez 0.10.5); no 4.1.x patch; EOL notices for 2.x/3.x only.
- **S38:** [Hadoop 3.5.0 compatibility guide](https://hadoop.apache.org/docs/r3.5.0/hadoop-project-dist/hadoop-common/Compatibility.html) — wire-protocol forward compatibility across minor releases; client-server "older clients … (or vice versa)"; ABI within a major release.
- **S39:** [Hadoop `hadoop-project/pom.xml` @ `rel/release-3.5.0`](https://raw.githubusercontent.com/apache/hadoop/rel/release-3.5.0/hadoop-project/pom.xml) — `zookeeper.version` 3.8.6, `curator.version` 5.2.0.
- **S40:** [ZooKeeper releases](https://zookeeper.apache.org/releases/) — current 3.10.0, stable 3.9.7, 3.8.8 maintenance; two-branch support policy.
- **S41:** [ZooKeeper news](https://zookeeper.apache.org/news/) — 3.10.0 announced 25 Nov 2026; 3.8.8 on 2 Nov 2026; compatibility sentences in the 3.6.0/3.7.0/3.8.0/3.9.0 announcements only.
- **S42:** [ZooKeeper 3.10.0 deployment/system requirements](https://zookeeper.apache.org/doc/r3.10.0/admin-ops/administrators-guide/deployment/) — drops JDK 8/11; "requires Java 17 or greater (JDK 17 LTS, JDK 21 LTS, JDK 25 LTS …)".
- **S43:** `org.apache.zookeeper.compat.ProtocolManager` API javadoc, ZooKeeper 3.9.7 API — quoted via search extract only; the documented path (<https://zookeeper.apache.org/doc/current/apidocs/zookeeper-server/org/apache/zookeeper/compat/ProtocolManager.html>) returned HTTP 404 on re-fetch, so it is not relied on.
- **S44:** [ZooKeeper 3.10.0 release notes](https://zookeeper.apache.org/doc/r3.10.0/overview/release-notes/) — ZOOKEEPER-4814 ("Protocol desynchronization after Connect for (some) old clients"), ZOOKEEPER-4944.
- **S45:** [Apache archive `/dist/hive/`](https://archive.apache.org/dist/hive/) — `hive-4.1.0/` (2025-07-30) and `hive-standalone-metastore-4.1.0/` present; no `hive-4.1.1/`.
- **S46:** [ASF download server `/hive/`](https://downloads.apache.org/hive/) — only 4.2.0, 4.2.1 and standalone-metastore 4.2.0/4.2.1 (plus 3.0.0) served.

### Rejected or deprioritised

- Vendor/consultancy blogs and upgrade guides on Spark 4.x, Iceberg 1.12.0 and Hive CVEs (e.g. `rangareddy.github.io`, `datadriven.io`, `dremio.com`, `osseva.io`, `aicassindra.com`) — useful for discovery only; every claim used here is taken from the upstream page or tag they pointed to.
- `answers.databricks.com`, AWS blogs, Red Hat docs and a `gympass/apache-ranger` fork — third-party restatements of Spark Connect / plugin compatibility; not authoritative.
- Apache JIRA release-note pages and mailing-list threads (Hive 4.1.x "no 4.1.1" discussion, Ranger maintainer reply on Trino plugins) — treated as context, not as evidence, because they are discussion rather than published compatibility statements.
- `mvnrepository.com` / Sonatype Guide pages — used only as a cross-check on artifact dates, never as the citation for a version fact.

## Missing evidence and validation limits

- **Hive 4.2.1 Maven publication.** The JIRA release-note listing for 4.2.1 (version 12357270) includes HIVE-30010 "All Hive Jar's were not published to public Maven repositories" (retrieved as a summary list, not opened per issue). Whether Hive 4.2.1's jars are all present in Maven Central was **not verified**; it matters for any dependency-complete offline bundle and should be checked before pinning.
- **Hive 4.1.0 release date.** The downloads page says 31 July 2025; the archive directory timestamp is 2025-07-30. Only the downloads-page date is quoted here; the discrepancy is recorded, not resolved.
- **Hive 4.1.x support status.** No EOL notice exists for 4.1.x, but the mailing-list discussions about not maintaining a second line are not evidence. The absence of a patch release is documented; the *reason* is not.
- **Trino's bundled HMS client version.** Trino 484's root POM does not expose a `hive.version` property under that name; the HMS Thrift client version Trino builds against was not established, so nothing is claimed about Trino's client-side Hive library.
- **Trino 484's Iceberg lock path against HMS 4.2.1.** The docs' HIVE-28121 note names 4.1.0/4.0.1; whether 4.2.1 satisfies it is not stated anywhere examined.
- **Ranger plugin behaviour.** Whether Ranger 2.9.0's 451-built plugin loads on Trino 484 is untested here. A Ranger maintainer mailing-list reply (2025-04-22) claims Ranger authorization has been available out of the box since Trino 466 with the plugin living in the Trino repository, while Ranger 2.9.0 still publishes a Trino plugin tarball — recorded as an unresolved discrepancy between a discussion statement and a shipped artifact, not as a finding.
- **`source_check` coverage.** One `source_check` call was made (ZooKeeper cross-minor compatibility) and returned **missing-evidence**, which is the recorded state for that claim. The remaining decision-critical claims rest on direct retrieval of the tagged/primary pages quoted above rather than on `source_check` validation; they were not independently re-validated by that tool.
