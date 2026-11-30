# Research: How CDP structures JDK support across its release trains

**Research date:** 2026-11-30 (environment clock).

**Context:** Evidence for [Establish how CDP structures JDK support across its release trains](https://github.com/jayyu-asl/OpenDataHub/issues/43), which must re-examine the runtime baseline of [Choose the Batch Lakehouse & HA artifact, runtime, and OS baseline](https://github.com/jayyu-asl/OpenDataHub/issues/24). The R1 baseline carries three JDK baselines (17/21/25) because its pinned upstream releases have disjoint Java floors; CDP is commonly cited as running its components on a single JDK. This asset establishes only what Cloudera and the upstream projects document. It does not evaluate whether OpenDataHub should adopt, reject or approximate the CDP model.

## Scope and evidence standard

Public primary sources only: Cloudera product documentation under `docs.cloudera.com` for CDP Private Cloud Base / Cloudera Base on premises / Cloudera Runtime 7.1.9, 7.3.1 and 7.3.2, Cloudera Data Warehouse on premises 1.5.5, Cloudera Manager 7.13.1, and the upstream project documentation, issue trackers and source repositories for Hadoop, Hive, Spark, Ranger, ZooKeeper, Iceberg and Trino. Documentation research only: nothing was installed, upgraded, benchmarked or deployed, no cluster or container was inspected, and no Cloudera support portal, support matrix login, PDF-only appendix or customer-specific build was read. A Cloudera statement is treated as evidence about CDP only and never as evidence about an upstream project; an upstream statement is never treated as a statement about a Cloudera build. Where a train is cited, the exact release identifier is given (for example "Cloudera Runtime 7.1.9", "Cloudera Runtime 7.3.2.0-957", "CDW on premises 1.5.5 SP4"), because Cloudera's page titles are stable while their content moves with service packs.

**Markers — D** = directly documented in a cited primary source (quoted or closely paraphrased). **L** = researcher inference drawn by combining cited primary statements; no source states the conclusion itself. **E** = estimate or extrapolation, including claims that could not be confirmed. Confidence describes the evidence, not operational readiness. Release-note pages are point-in-time: the 7.1.9 pages inspected carry `dateModified` 2024-07-19 and the rolling "latest" pages 2026-01-27, so a later service pack may have changed a statement quoted here.

## Summary

Cloudera does not document one single JDK as mandatory for CDP as a whole across the period examined. Cloudera Runtime 7.1.9 certified three JDKs (8, 11, 17) but required **one JDK per cluster, at one exact update level**; Cloudera Runtime 7.3.1 made 17 the default and removed 11; Cloudera Runtime 7.3.2 / Cloudera Manager 7.13.2 made 17 the only supported JDK. Homogeneity inside a cluster is therefore real and enforced by support policy, whereas the pinned upstream components do **not** share one Java band by construction — Hadoop 3.1.1 and Hive 3.1.3000 sit on Java-8-era upstream code and only run on 17 because Cloudera carries its own patches and per-release JDK certification work (D). The one clearly identified case in the current on-premises estate where a shipped component's upstream floor is *newer* than CDP's declared standard is Trino: CDW on premises 1.5.5 SP4 ships Trino 0.481.1, and upstream Trino has required JDK 25 since release 479 (D); which JDK the Trino runtime image actually uses is not documented on the pages inspected (E).

## Findings

### 1. Java support is declared per train and per cluster, and the number of certified JDKs shrinks over time

**Claim:** CDP's Java support is a train-level platform attribute, not a per-component attribute, and it narrowed from three JDKs to one between 7.1.9 and 7.3.2. **Sources:** [1][2][3][8][10]. **Support:** D. **Confidence:** high.

| Train (release identifiers) | Cloudera Manager | Cloudera Runtime data plane | Documented deviation | Mixed JDK |
| --- | --- | --- | --- | --- |
| CDP Private Cloud Base 7.1.9 / 7.1.9 SP1 / 7.1.9 SP2 (Cloudera Runtime 7.1.9.x, Cloudera Manager 7.11.3, CHF7 for 17) | 8, 11, 17 | 8, 11, 17 — one per cluster | Spark 2.4.8 cannot run on 17; per-application Java 11 workaround documented | Not supported within a cluster; different clusters may use different JDKs |
| Cloudera Runtime 7.3.1 (Cloudera Manager 7.13.1 in the same doc set) | 17 (default); 11 removed; status of 8 on premises not established here | 17 (default); 11 removed | none identified in the inspected pages | One JDK per cluster |
| Cloudera Runtime 7.3.2 / Cloudera Manager 7.13.2 | 17 only | 17 only | none identified | Moot — only one JDK is supported |

Direct statements: "Azul OpenJDK, OpenJDK 8, OpenJDK 11, and OpenJDK 17 are TCK certified for CDP" [3]; the FIPS prerequisite table gives the introduction points — OpenJDK/Oracle JDK 8 → Cloudera Runtime 7.1.9 with Cloudera Manager 7.11.3, JDK 11 → 7.1.9 CHF 3 with 7.11.3 CHF3, OpenJDK 17 → 7.1.9 SP1 with 7.11.3 CHF7 [2]; "Default for all new environments: … JDK version: JDK 17 … No longer supported: JDK 11 no longer supported (removed)" for Cloudera Runtime 7.3.1 [8]; "Cloudera Runtime 7.3.2 and Cloudera Manager 7.13.2 support JDK 17 only (OpenJDK, OracleJDK, and AzulJDK). Cloudera removed support for JDK 8 and JDK 11 in this release." [10]. The 7.1.9 documentation states the general position as "Cloudera Data Platform currently supports 3 major JDK versions in general: 8, 11, 17" [24].

**L:** "CDP runs its components on a single JDK" is accurate only for 7.3.2-and-later inside one cluster; for the 7.1.9 train it describes a per-cluster choice among three certified JDKs, and the documentation never states that the whole product estate shares one JDK.

### 2. Cloudera Manager and the runtime data plane are governed by the same JDK table, not separate ones

**Claim:** The inspected pages present one JDK requirement covering Cloudera Manager and Cloudera Runtime services together; the only divergence found is that Cloudera Manager and Runtime differ in TLS capability on JDK 17, not in JDK version support. **Sources:** [1][2][5]. **Support:** D. **Confidence:** high for the shared table; medium for "no separate CM matrix exists" (absence of evidence).

"CDP Private Cloud Base comprises of Cloudera Manager and Runtime services. Understand the specific JDK requirements for your deployments." is the framing of the single Java Requirements page, whose tables list Azul, Oracle and OpenJDK versions once for the product [1]. The FIPS table pairs a minimum Runtime version with a minimum Cloudera Manager version for each JDK, i.e. the same JDK is certified for both [2]. The rolling upgrade page states: "With JDK 17, Cloudera Manager supports both TLS 1.2 and TLS 1.3, while Cloudera Runtime release supports TLS 1.2 only." [5] — a capability difference at the same JDK level, not a version difference.

**L:** A deployment can in principle run the Cloudera Manager server on a different JDK from its clusters because the documented constraint is scoped to cluster hosts (Finding 3); no Cloudera page inspected states that this combination is supported or unsupported, so it is recorded as unconfirmed rather than as a documented allowance.

### 3. Within a cluster one JDK and one exact update level is mandatory; the only documented relaxation is a per-application workaround

**Claim:** Mixed JDK across cluster hosts is explicitly unsupported, and the single documented exception is a per-job `JAVA_HOME` override for Spark 2 on a JDK 17 cluster, presented as a workaround rather than as a supported configuration. **Sources:** [4][5]. **Support:** D. **Confidence:** high.

- "Running Cloudera Runtime hosts within the same cluster on different JDK releases is not supported. All cluster hosts must use the same JDK update level." [4]
- "Running Runtime nodes within the same cluster on different JDK releases is not supported. All cluster hosts must use the exact same JDK update level." [5]
- "While CDP Private Cloud Base 7.1.9 supports OpenJDK 17, Spark 2 does not. Running Spark 2 jobs on a cluster using JDK 17 causes jobs to fail with an `InaccessibleObjectException`. **Workaround:** … configure the `spark-submit` command to use a compatible Java version (such as Java 11) by specifying the `JAVA_HOME` path: `--conf spark.yarn.appMasterEnv.JAVA_HOME=/usr/lib/jvm/java-11-openjdk` … `--conf spark.executorEnv.JAVA_HOME=…`" [5]

**L:** this is the only inspected place where two JDKs run on the same host set at the same time, and Cloudera frames it as a workaround for one component, scoped to submitted applications — not as mixed-JDK operation of the cluster. It also confirms that Cloudera's answer to a component that cannot follow the cluster JDK was, for this case, "keep the old component, run it on the old JDK per job", not "backport Spark 2 to 17".

### 4. The pinned component sets do not share one upstream Java band by construction

**Claim:** At every train examined, at least two pinned components are materially older than the JDK the train certifies, so the shared Java band is produced by Cloudera's build work rather than by version selection. **Sources:** [6][7][9][16][17][18][19]. **Support:** D (published versions and upstream statements) plus L (the combination). **Confidence:** high for versions; medium for the per-component upstream-floor comparison where noted.

| Component | 7.1.9 pin | 7.3.1 pin | 7.3.2 pin | Upstream Java position at that version |
| --- | --- | --- | --- | --- |
| Apache Hadoop (HDFS/MapReduce/YARN) | 3.1.1.7.1.9.0-387 | 3.1.1.7.3.1.0-197 | 3.4.2.7.3.2.0-957 | "Apache Hadoop from 3.0.x to 3.2.x now supports only Java 8"; "3.3 and upper supports Java 8 and Java 11 (runtime only)"; server side requires JDK 17 only from 3.5 [16] |
| Apache Hive | 3.1.3000.7.1.9.0-387 | 3.1.3000.7.3.1.0-197 | 3.1.3000.7.3.2.0-957 | Hive 3.x build enforces Java 8 ("HIVE only supports Java 8", HIVE-25799) [18] |
| Apache Spark | 2.4.8 (base) and 3.3.2 (CDS 3.3) | 3.4.1 (base) | 3.5.4 | "Spark runs on Java 8/11/17" for 3.4.x/3.5.x [17] |
| Apache Ranger | 2.4.0.7.1.9.0-387 | 2.4.0.7.3.1.0-197 | 2.6.0.7.3.2.0-957 | Java 17 support for build and runtime is fixed in Ranger 3.0.0; "Currently only Java 8 and 11 are supported" (RANGER-4076) [19] |
| Apache ZooKeeper | 3.8.1.7.1.9.0-387 | 3.8.1.7.3.1.0-197 | 3.8.5.7.3.2.0-957 | not verified in this pass (E) |
| Apache Iceberg | 1.3.0.7.1.9.0-387 | 1.3.1.7.3.1.0-197 | 1.5.2.7.3.2.0-957 | not verified in this pass (E) |
| Trino | not a Cloudera Runtime component | not a Cloudera Runtime component | not a Cloudera Runtime component | shipped separately through CDW on premises: 0.481.1 in 1.5.5 SP4 [12]; upstream requires JDK 25 since 479 [14][15] |

Version pins are the published component-version pages [6][7][9]. Cloudera explains its version string as `[Apache component version].[Runtime version]-[Runtime build]`, and service labels such as "Hive on Tez 1.0.0" are not engine versions [6]. **L:** for 7.1.9 and 7.3.1, a 3.1.1 Hadoop and a 3.1.3000 Hive running under JDK 17 is several upstream releases ahead of what those upstream versions support — the band is held by vendor backports, not by the pin. By 7.3.2 the pins moved to Hadoop 3.4.2, Spark 3.5.4, Ranger 2.6.0 and HBase 2.6.3 (component "rebases" in the release summary), which narrows but does not eliminate the gap: Ranger 2.6.0 still predates the upstream Java 17 work that landed in 3.0.0 [19]. **L (caution):** for Hive, CDP's own build string is `3.1.3000`, which must not be normalised to upstream `3.1.3`; the upstream-Java row states the family position, not a bit-for-bit comparison.

### 5. Cloudera documents the patch/backport mechanism, and documents JDK-version support as per-component certification

**Claim:** Cloudera publishes both the applied-patch inventory per component and explicit "component now supports JDK X" statements, and its Cloudera Manager release notes show JDK 17 compatibility being repaired feature by feature rather than by re-pinning components. **Sources:** [20][21][22][23]. **Support:** D. **Confidence:** high.

- Patch inventory: each component's "Fixed Issues" page ends with an **"Apache patch information"** list of upstream JIRA identifiers applied to that build; the Kudu page for Cloudera Runtime 7.1.9 lists KUDU-1945 … KUDU-3479, alongside the vendor ticket "CDPD-54929: Kudu - Support for JDK17 in all sub-components" [20].
- Component-level JDK certification as a release feature: "HBase supports Oracle JDK version 17.0.6 starting from CDP Runtime 7.1.9" [22]; "Although Impala is primarily written in C++, it does use Java … From this release, the officially supported JVMs for Impala will include JDK 17 along with the existing Oracle and OpenJDK variants of 8 and 11." [23]
- Continuing JDK 17 repair in Cloudera Manager 7.13.1: "OPSAPS-74748, OPSAPS-74666: Snapshot replication policy, on-demand snapshots, and HBase snapshot export do not work on JDK17 … now resolved"; "DMX-4648, OPSAPS-75988: First-time setup of HBase replication fails because of Java 17 compatibility issues … now resolved"; "OPSAPS-71259: Cloudera Manager displays an invalid configuration warning on hosts running Java 17 … the internal version check evaluated Java compatibility only against earlier runtime release definitions." [21]
- Runtime configuration shims instead of code changes where possible: Cloudera publishes required `--add-opens`/`--add-exports` flags per service for JDK 17 (YARN/MapReduce, Hive on Tez, Ranger Admin, Ranger Tagsync, Ranger Usersync, Ranger KMS), pre-configured by default only from Cloudera Manager 7.13.1/7.13.2 with Cloudera Runtime 7.3.1/7.3.2, and manual for 7.1.9 base/SP1/SP2 [1][5].

**L:** the mechanism is "keep the upstream version lineage, carry patches and configuration shims, and certify the JDK per component per release". The inspected pages do not disclose whether any component is a hard fork; the visible artefacts are per-release patch lists, rebases and vendor tickets, which is weaker than a fork but stronger than stock upstream.

### 6. Trino sits outside the runtime parcel set, tracks an identifiable upstream version, and has a newer Java floor than the platform standard

**Claim:** In CDP's on-premises estate Trino is delivered by Cloudera Data Warehouse (a separate Kubernetes-era data service), its version maps transparently onto an upstream Trino release, and that upstream release requires JDK 25 — newer than the JDK 17 that Cloudera Runtime 7.3.2 declares as its only JDK. **Sources:** [12][13][14][15]. **Support:** D for each statement; L for combining them. **Confidence:** high for versions and floors; the JDK actually used inside the Trino image is E (unconfirmed).

- CDW on premises 1.5.5 version table: SP4 → Trino `0.481.1.2026.0.24.1-10` (runtime `2026.0.24.1-10`), SP3 → `0.479.1.2025.0.21.1-45`, SP2 → `0.476.1.2025.0.20.2-26`, SP1 → `0.451.1.2025.0.19.1000-43`; the same table lists Hive `3.1.3000.2026.0.21.5-18` and Iceberg `1.5.2.2026.0.21.5-18` [12]. The CDW SP4 "What's new" page repeats "Trino runtime version 2026.0.24.1-10" [13].
- Upstream: "⚠️ Breaking change: Require JDK 25 to build and run Trino" (release 479, 14 Dec 2025) [14]; the deployment guide states Trino "requires a 64-bit version of Java 25, with a minimum required version of 25.0.1 … Earlier versions such as Java 8, Java 11, Java 17, Java 21 or Java 24 do not work." [15]
- Trino is absent from the Cloudera Runtime 7.1.9, 7.3.1 and 7.3.2 component-version lists [6][7][9], so it is not part of the parcel set whose JDK the uniform-JDK rule governs.

**L:** an upstream Trino 481 binary cannot start on JDK 17 [15]; therefore either the CDW Trino image carries its own JDK 25 (consistent with upstream shipping a JDK 25 Docker image from 478/479 [14]) or Cloudera maintains a patched Trino that runs on an older JDK. No inspected page states which. Either way, the single-JDK description of CDP does not extend to the Trino component of the on-premises estate at the 7.3.2/1.5.5 generation.

### 7. The baseline moved by re-baselining whole clusters, and the component that could not follow was retired rather than dual-JDK'd

**Claim:** The documented 8/11 → 17 transition is a cluster-wide JDK replacement plus rolling restart, with a fallback to the previous JDK only for the duration of the transition; components unable to run on the new JDK were documented as exceptions and, in Spark 2's case, removed from the next train. **Sources:** [5][6][7][8][11]. **Support:** D. **Confidence:** high.

- Documented upgrade mechanics: install OpenJDK 17 on all hosts, verify with `alternatives --config java`, restart Cloudera Manager Server, restart Cloudera Management Services, "restart the cluster (rolling restart if ZDR is required) to make the cluster run on JDK17", then "remove the older JDK releases from all hosts" [11]. The non-JDK-17 starting point first points the cluster's Java Home Directory at the old JDK, upgrades Cloudera Manager to a JDK 17 release, then resets the override so services pick up system JDK 17 — i.e. a temporary, controlled mixed state during the transition, then a single JDK [11].
- Spark 2 was deprecated in Cloudera Runtime 7.1.9 ("7.1.9 is the last runtime release where Spark 2 is supported") and is absent from the Cloudera Runtime 7.3.1 component list, which pins Spark 3.4.1 only [6][7]. Its JDK 17 incompatibility is documented with a workaround while it existed [5].
- Cloudera Runtime 7.3.1 removed JDK 11 outright, so a JDK 11 cluster had to move to 17 (or to 8, per Cloudera's cloud upgrade advisor for the unified release) before upgrading [8].

**L:** the pattern is "raise the platform floor, retire what cannot follow, and carry the rest with patches". No inspected page documents a long-lived per-component JDK assignment inside a cluster, and none documents a supported mixed-JDK cluster.

### 8. Direction of the mismatch: current CDP runs components *ahead of* their upstream Java support, with no inspected case of a component *behind* its upstream floor

**Claim:** The question "does any current CDP release ship a Java version that no longer matches the upstream project's own floor at the same version" resolves, on the evidence inspected, in the opposite direction for the parcel set — CDP certifies components on JDKs their upstream versions do not support — while the only place where the upstream floor is newer than CDP's standard is the separately delivered Trino. **Sources:** [9][10][12][14][15][16][18][19]. **Support:** D for the individual statements, L for the conclusion. **Confidence:** medium-high.

- Ahead of upstream: Ranger 2.6.0 on JDK 17 (upstream Java 17 support fixed in 3.0.0) [9][19]; Hadoop 3.4.2 on JDK 17 (upstream 3.3+ documented as Java 8 and 11 runtime, JDK 17 server side only from 3.5) [9][16]; Hive 3.1.3000 on JDK 17 (Hive 3.x build targets Java 8) [9][18].
- Behind upstream: Trino 0.481.1 whose upstream requires JDK 25, in a product whose platform JDK is 17 [10][12][14][15] — but as a separate data service, and with the actual image JDK unconfirmed (E).
- No inspected page shows a component pinned to an upstream version *older* than the JDK that version requires (for example a Trino 481 lineage run on 17 inside the parcel set), so that specific failure mode is "none found", not "ruled out".

## Contradictions

1. **Absolute vs scoped mixed-JDK prohibition.** The reference-architecture guide and the Java Requirements page state flatly that different JDK releases on cluster hosts are unsupported [4][5], while the same Java Requirements page documents running Spark 2 jobs on JDK 11 `JAVA_HOME` overrides on a JDK 17 cluster [5]. These are reconcilable only by reading the prohibition as host/role-level and the Spark 2 note as an application-level workaround; Cloudera does not say which reading governs support.
2. **"Single JDK" vs three certified JDKs.** Secondary summaries of CDP as a single-JDK product conflict with the 7.1.9 documentation, which certifies 8, 11 and 17 simultaneously (per cluster) and states "CDP currently supports 3 major JDK versions in general" [1][2][24]. The single-JDK description matches 7.3.2-and-later only [10].
3. **Platform JDK 17 vs shipped Trino 481.** Cloudera Runtime 7.3.2 states JDK 17 only [10], while CDW on premises 1.5.5 SP4 ships upstream Trino 481, which upstream requires JDK 25 to run [12][14][15]. Both are current Cloudera products; the pages do not acknowledge the difference, and the Trino image JDK is not documented (E).
4. **Version-string ambiguity.** Cloudera's `3.1.3000` Hive and `0.481.1` Trino strings are not directly comparable: the first is a Cloudera lineage label, the second visibly embeds an upstream Trino release. Treating both as upstream versions would misstate one of them [6][12].

## Unconfirmed

- The JDK inside the CDW Trino runtime image (and the CDW Hive/Impala runtime images, version `2026.0.21.x`). No Cloudera page inspected states it, and the upstream requirement alone does not prove the image contents.
- Whether Cloudera Runtime 7.3.1 still supported JDK 8 on premises. The 7.3.1 page says 17 is the default and 11 is removed [8]; the 7.3.2 page says 8 and 11 were removed *in 7.3.2* [10]; a Cloudera cloud upgrade-advisor page instructs moving the default from 11 to 8 as part of the 7.3.1 upgrade, which implies 8 remained usable there but concerns Cloudera on cloud, not on premises.
- Whether Cloudera Manager may run a different JDK from the clusters it manages. No statement found either way; the uniform-JDK wording is scoped to cluster hosts [4][5].
- Upstream Java positions for ZooKeeper 3.8.1/3.8.5 and Iceberg 1.3.x/1.5.2 (including whether CDP's Iceberg is used as a library rather than a service with its own JVM).
- Whether any CDP component is a hard fork rather than a patched upstream lineage. Only patch lists, rebases and vendor tickets are public [20].
- The Cloudera Support Matrix (`supportmatrix.cloudera.com`), which every Cloudera Java page defers to for "detailed information about supported JDK versions" [1][5], was not consulted; its per-component JDK rows could refine or contradict Findings 2 and 4.
- Exact per-service-pack JDK statements for older 7.1.x service packs (7.1.7 SP3, 7.1.8) beyond the "JDK 17 certified from 7.1.9 SP1" boundary [2][11].

## Sources

**Kept — fetched public primary sources**

1. [Java Requirements, CDP Private Cloud Base 7.1.9 / Cloudera Manager 7.11.3](https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-java-requirements.html) — JDK 8/11/17 tables, JDK 17 flags per service, "Uniform JDK Requirement across Cluster Hosts", TLS matrix.
2. [System Requirements (FIPS), CDP Private Cloud Base 7.1.9](https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/system_req_fips.html) — per-JDK minimum Runtime and Cloudera Manager versions.
3. [Operating System Requirements, CDP Private Cloud Base 7.1.9](https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/installation/topics/cdpdc-os-requirements.html) — "TCK certified for CDP" statement for 8/11/17.
4. [Java guidelines, CDP Private Cloud Base reference architecture](https://docs.cloudera.com/cdp-reference-architectures/latest/cdp-pvc-base-ra/topics/ra-cdpdc-java.html) — concise mixed-JDK prohibition, same update level.
5. [Java Requirements, CDP Private Cloud Base upgrade (rolling, `dateModified` 2026-01-27)](https://docs.cloudera.com/cdp-private-cloud-upgrade/latest/upgrade/topics/cdpdc-java-requirements.html) — JDK 17 minimum 17.0.11, Spark 2 / JDK 17 workaround, uniform-JDK note, TLS scoping.
6. [Cloudera Runtime 7.1.9 component versions](https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/runtime-release-notes/topics/rt-pvc-runtime-component-versions.html) — version string semantics and the 7.1.9 pin set.
7. [Cloudera Runtime 7.3.1 component versions](https://docs.cloudera.com/runtime/7.3.1/public-release-notes/topics/rt-runtime-component-versions_731.html) — 7.3.1 pin set.
8. [What's new in Platform Support, Cloudera Runtime 7.3.1](https://docs.cloudera.com/runtime/7.3.1/public-release-notes/topics/rt-whats-new-platform-support.html) — JDK 17 default, JDK 11 removed.
9. [Cloudera Runtime 7.3.2 component versions (7.3.2.0-957)](https://docs.cloudera.com/runtime/7.3.2/public-release-notes/topics/rt-runtime-component-versions_732.html) — 7.3.2 pin set including Hadoop 3.4.2, Ranger 2.6.0, Spark 3.5.4, Iceberg 1.5.2, ZooKeeper 3.8.5.
10. [Operating System Requirements, CDP Private Cloud Base 7.3.2](https://docs.cloudera.com/cdp-private-cloud-base/7.3.2/cdp-private-cloud-base-installation/topics/cdpdc-os-requirements.html) — "JDK 17 only", removal of JDK 8 and 11 for Runtime 7.3.2 / Manager 7.13.2.
11. [Cloudera JDK upgrade path options](https://docs.cloudera.com/cdp-private-cloud-upgrade/latest/upgrade-cdp/topics/ug_jdk8-cdp.html) — documented cluster-wide JDK replacement procedure and temporary override.
12. [Version information for Cloudera Data Warehouse on premises components, 1.5.5](https://docs.cloudera.com/data-warehouse/1.5.5/release-notes/topics/dw-private-component-runtime-versions.html) — Trino 0.481.1 / 0.479.1 / 0.476.1 / 0.451.1 per service pack, Hive 3.1.3000, Iceberg 1.5.2.
13. [What's new in Cloudera Data Warehouse on premises 1.5.5 SP4](https://docs.cloudera.com/data-warehouse/1.5.5/release-notes/topics/dw-private-cloud-whats-new-155-sp4.html) — "Trino runtime version 2026.0.24.1-10".
14. [Trino release 479 (14 Dec 2025)](https://trino.io/docs/current/release/release-479.html) — "Breaking change: Require JDK 25 to build and run Trino".
15. [Deploying Trino (Trino 484 documentation)](https://trino.io/docs/current/installation/deployment.html) — Java 25 minimum 25.0.1; Java 17/21/24 do not work.
16. [Hadoop Java Versions (Apache Hadoop wiki)](https://cwiki.apache.org/confluence/spaces/HADOOP/pages/100827883/Hadoop+Java+Versions) — Java 8 only for Hadoop 3.0.x–3.2.x; 8/11 for 3.3+; JDK 17 server side from 3.5.
17. [Spark 3.4.1 overview (Apache Spark documentation)](https://downloads.apache.org/spark/docs/3.4.1/) — "Spark runs on Java 8/11/17".
18. [apache/hive PR #2866 (HIVE-25799)](https://github.com/apache/hive/pull/2866) — Hive 3.x build rule "HIVE only supports Java 8".
19. [ASF Jira RANGER-4076](https://issues.apache.org/jira/browse/RANGER-4076) — "Support Java 17 for build and runtime", fix version 3.0.0, "Currently only Java 8 and 11 are supported".
20. [Fixed Issues in Apache Kudu, Cloudera Runtime 7.1.9](https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/runtime-release-notes/topics/rt-pvc-fixed-issues-kudu.html) — CDPD-54929 JDK 17 work and the "Apache patch information" JIRA inventory format.
21. [Fixed Issues, Cloudera Manager 7.13.1](https://docs.cloudera.com/cloudera-manager/7.13.1/manager-release-notes/topics/cm-fixed-issues-7131.html) — JDK 17 compatibility fixes (OPSAPS-71259, OPSAPS-74748/OPSAPS-74666, DMX-4648/OPSAPS-75988).
22. [What's New in Apache HBase, Cloudera Runtime 7.1.9](https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/runtime-release-notes/topics/rt-pvc-whats-new-hbase.html) — "HBase supports Oracle JDK version 17.0.6 starting from CDP Runtime 7.1.9".
23. [What's New in Apache Impala, Cloudera Runtime 7.1.9](https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/runtime-release-notes/topics/rt-pvc-whats-new-impala.html) — Impala JDK 17 support added alongside 8 and 11.
24. [CDS 3 Powered by Apache Spark, CDP Private Cloud Base 7.1.9](https://docs.cloudera.com/cdp-private-cloud-base/7.1.9/cds-3/spark-cds-3.pdf) — "Cloudera Data Platform currently supports 3 major JDK versions in general: 8, 11, 17".

**Rejected/deprioritized**

- `supportmatrix.cloudera.com` — the authority Cloudera defers to, but not machine-readable without a session; not consulted, recorded as a gap rather than guessed at.
- Cloudera Data Warehouse "on cloud" pages — same product family, different delivery model and JDK estate; used only for discovery, not as on-premises evidence.
- Third-party summaries of Cloudera Trino version progression (vendor blog/partner knowledge base) and a Dell InfoHub upgrade note naming OpenJDK 11 for a 7.1.8→7.1.9-CHF1 project — consistent with the primary pages but redundant, and one customer project's JDK choice is not a support statement.
- Stack Overflow / DeepWiki / Medium material on Spark and Ranger JDK options — discovery only; every retained upstream claim is cited to the project's own docs, Jira or repository.
- Cloudera release-note PDFs — superseded by the HTML pages they bundle, which carry the same tables with visible modification dates.

## Next steps

1. Resolve the Trino image JDK: inspect the CDW on premises 1.5.5 SP4 Trino virtual-warehouse image or its published prerequisites. This is the single fact that decides whether the on-premises CDP estate at 7.3.2 is JDK-17-homogeneous or 17+25.
2. Consult the Cloudera Support Matrix for the per-component JDK rows, which would confirm or contradict the "one JDK per train" reading in Finding 2 and the component deviations in Finding 4.
3. Establish the 7.3.1 on-premises status of JDK 8 from the 7.3.1 installation requirements page (not yet read), so the transition table in Finding 1 has no inferred cell.
4. Verify ZooKeeper 3.8.x and Iceberg 1.3/1.5 upstream Java positions if those two components are ever cited as band-shaping.
