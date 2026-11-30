# R1 query, scheduling and security service release anchors

**Research date:** 2026-11-30 (environment clock). **Context:** [Establish current R1 query, scheduling and security service release anchors](https://github.com/jayyu-asl/OpenDataHub/issues/36), prerequisite research for [Choose the Batch Lakehouse & HA artifact, runtime, and OS baseline](https://github.com/jayyu-asl/OpenDataHub/issues/24) under the [Batch Lakehouse & HA release planning map](https://github.com/jayyu-asl/OpenDataHub/issues/23).

## Scope and evidence standard

This is a public-primary-source, documentation/source-manifest study, **not a tested compatibility matrix** and not a release baseline. No service was installed, no query, DAG or policy was executed, and no artifact was downloaded, unpacked or verified. **D** means officially documented capability or upstream tagged-source evidence; **L** means an explicit upstream limitation or documented constraint; **E** means a combination that remains an unverified/experimental inference requiring an experiment. D does not imply verified operation in OpenDataHub, and a citation here is not legal clearance, redistribution approval or certification.

The items covered are exactly those named in issue #36: Apache Trino (server plus Iceberg and Hive connectors), Apache Airflow (plus the Apache Spark and PostgreSQL providers the batch path needs), Apache Ranger (artifact form, plugins, Java, policy/audit stores) and FreeIPA with 389-ds, BIND and certmonger as packaged in candidate enterprise Linux lines. Hive, Spark, Iceberg, HMS, HDFS, YARN and Ozone runtime anchors are established by [lakehouse-core-interoperability.md](lakehouse-core-interoperability.md) and are not re-derived here; where this report needs one, it cites the same upstream family of sources and says so.

**Retrieval note.** Trino pages under `/docs/current/` resolved to 484 on the research date and are cited as such. Airflow pages under `/stable/` resolved to the 3.4.0 documentation set. Rocky Linux repository directory listings are used as evidence for *enterprise-Linux-rebuild* packaging; Red Hat's own subscription content was not inspected, and AlmaLinux and non-x86_64 architectures were not checked (see **Missing evidence**).

## 1. Release identity at a glance

| Item | Current release identity | Release date | Where observed |
| --- | --- | --- | --- |
| Trino (server, Iceberg, Hive connectors) | **484** | 2026-10-15 | Release notes header "Release 484 (15 Oct 2026)" [S2]; `/docs/current/` = 484 [S5] |
| Trino prior 2026 releases | 483, 482, 481, 480 | 2026-07-17, 2026-06-25, 2026-05-11, 2026-03-24 | Release-notes index [S1] |
| Airflow | **3.4.0** (series 3) | 2026-11-06 | Release notes heading and GitHub tag [S12, S13] |
| Airflow Spark provider | **6.3.5** | 2026-11-23 | PyPI project page [S19] |
| Airflow PostgreSQL provider | **7.1.2** | not stated on the index page examined | Provider docs index [S22] |
| Ranger | **2.9.0** | 2026-08-08 per project release notes; ASF catalog metadata 2026-08-05 | [S24, S32] (see **Contradictions**) |
| Ranger prior releases | 2.8.0, 2.7.0 | 2026-02-26, 2025-07-30 | Release index [S23] |
| FreeIPA | **4.13.5** (series 4.13) | 2026-11-09 | Codeberg tag/release [S35, S36]; notes [S34] |
| FreeIPA series start | 4.13.0 | 2025-12-04 | Codeberg tag [S35] |
| FreeIPA in EL rebuilds | **4.13.4** (EL9 and EL10) | packaged 2026-11-11/12 | Rocky 9/10 AppStream listings [S40, S41] |

## 2. Apache Trino 484

**Release identity and cadence.** 484 is the release documented as current, dated 2026-10-15; the 2026 series observed is 480–484 [S1, S2, S5]. **L / missing evidence:** the pages examined state no LTS, maintenance-window or supported-older-version policy — only "the current Trino release is version 484" [S5]. No documented statement was found that any older Trino line receives fixes, so "maintained branches" cannot be asserted from primary sources here.

**Runtime requirement is narrow and enforced.** Trino requires a 64-bit Java **25**, minimum **25.0.1**; the deployment guide states that Java 8, 11, 17, 21 and 24 "do not work" and that Java 26 is not supported/not tested; Eclipse Temurin is the tested distribution and is the JDK in the Trino image [S3]. The startup check enforces `Version.parse("25")` as the minimum and rejects other vendors' version levels below it [S4]. Linux must be 64-bit, with `nofile` 131072 and `nproc` 128000 recommended, and the JVM temp directory must not be mounted `noexec` [S3].

**Architecture coverage.** The deployment guide requires 64-bit Linux [S3]. The runtime check accepts `amd64`, `aarch64` and `ppc64le` — warning that "Support for the POWER architecture is experimental" — and fails any other Linux architecture; macOS `x86_64`/`aarch64` pass the check but the server guide is Linux-oriented [S4]. **D**, with POWER explicitly **E**.

**Artifact forms.** `trino-server-484.tar.gz` (default tarball "contains all plugins", must be configured), `trino-server-core-484.tar.gz` (minimal plugin set, intended as a base for custom tarballs), `trino-cli-484`, `trino-jdbc-484.jar` from Maven Central, container `trinodb/trino:484`, and the separate `trino-packages` project for a pre-configured tarball [S3, S5]. Trino ships no JDK; the runtime is a customer-or-platform-supplied prerequisite [S3].

**Verification material — missing evidence.** The download and deployment pages examined name the artifacts and their GitHub release URLs but document **no** checksum or signature files for the tarballs, CLI or JDBC driver [S3, S5]. Whether signed/checksummed verification material exists for Trino 484 (for example as GitHub release assets) was not confirmed in this pass. Treat disconnected-admission verification for Trino as an open gap, not as satisfied.

**License.** Apache License 2.0 at tag 484 [S9]. Redistribution conditions are the standard Apache-2.0 §4 terms (license copy, modified-file notices, retention of attribution, NOTICE propagation) [S9]. No Trino-specific trademark or branding constraint was examined; do not read this as clearance.

**Iceberg connector (484).** **D:** supports Iceberg table spec versions 1 and 2, with format version 3 "experimental" [S6]. Catalog types: `hive_metastore` (the default), `glue`, `jdbc`, `rest`, `nessie`, `snowflake` [S6]. Documented file systems: Azure, GCS, S3 and HDFS, with `fs.hadoop.enabled` for HDFS only [S6]. Requirements are coordinator **and** worker network access to both the catalog and the data storage [S6]. **D:** Kerberos authentication is supported for the Hive metastore and HDFS using the Hive connector's parameters [S6]. **L:** `iceberg.encryption.kms-type` is required to *read* encrypted tables and "Writing to encrypted tables is not supported" [S6]. **D:** `iceberg.security` accepts `ALLOW_ALL`, `SYSTEM`, `READ_ONLY`, `FILE`; only `SYSTEM` delegates to a system access-control implementation such as Ranger [S6]. **D:** fault-tolerant execution supports reads and writes under any retry policy [S6].

**Hive connector (484).** **D:** requires an HMS or a compatible metastore such as AWS Glue, plus a supported file system; coordinator and workers need network access to both; HMS Thrift defaults to port 9083; supported formats ORC/Parquet/Avro with a fixed SerDe allow-list [S7]. **D and important for scope:** "Trino only uses the first two components: the data and the metadata. It does not use HiveQL or any part of Hive's execution environment" [S7] — the Hive connector does not pull HS2/Tez into the dependency closure. **D:** with an HMS 3.x it reads and writes insert-only and ACID tables; `UPDATE` only on transactional ORC; `MERGE` only on ACID; ACID tables written by Hive Streaming Ingest are unsupported; `hive.security` accepts `allow-all`, `read-only`, `file`, `sql-standard` [S7]. **L:** Parquet modular encryption is read-only; "Writing encrypted Parquet files is not supported" [S7].

**Ranger coupling.** Trino 484 carries its own `plugin/trino-ranger` module [S10]. Its Ranger access-control documentation requires a Ranger deployment and "access to an audit store using Solr, HDFS, Log4J, Elasticsearch, or S3", and states that "Apache Ranger 2.5.0 and greater include the required Trino service definition" [S8]. **E:** Ranger's separately published 2.9.0 Trino plugin is compiled against `trino-spi`/**451** and airlift 0.192 [S29], while Trino is at 484 [S1] and neither the Trino page [S8] nor the Ranger page [S25] documents a supported Trino-version range for that plugin. Whether the standalone Ranger plugin artifact or the plugin bundled in the Trino tarball is the correct delivery for 484 is **not established** by the sources examined.

## 3. Apache Airflow 3.4.0 and the batch-path providers

**Release identity and lifecycle.** Airflow 3.4.0 released 2026-11-06 [S12, S13]. The lifecycle table lists series 3 at patch 3.4.0, state "Maintenance", first release 2025-04-22, with limited-maintenance and EOL dates "TBD", and lists 2.11.2 as EOL as of 2026-04-22 [S11]. **D:** only the 3.x series is currently supportable; **L:** the project publishes no dated EOL for 3.x, so a support window cannot be derived from upstream.

**Runtime support.** `requires_python` is `!=3.15,>=3.11`, with classifiers for Python 3.11, 3.12, 3.13 and 3.14, and the package README's requirement table gives Platform "AMD64/ARM64" for stable 3.4.0 [S14]. Airflow 2.11.2 supported 3.10–3.12, so a Python 3.10 assumption carried from Airflow 2 does not hold for 3.4.0 [S14].

**Artifact forms and the split distribution.** PyPI carries `apache_airflow-3.4.0-py3-none-any.whl` and `apache_airflow-3.4.0.tar.gz`, and the release metadata declares `has_sig: false` for both — PyPI itself supplies digests, not OpenPGP signatures [S14]. **D, decision-relevant:** 3.4.0 is a thin metapackage whose `requires_dist` pins `apache-airflow-core==3.4.0` and `apache-airflow-task-sdk==1.4.0`, so an offline closure must capture at least three Airflow distributions plus the selected providers, not one wheel [S14]. The release also publishes the `apache/airflow:3.4.0` image and a `constraints-3.4.0` constraint tree [S13]; provider packages are additionally published to `downloads.apache.org/airflow/providers/` with `.asc` and `.sha512` files [S22]. **D:** license is Apache-2.0 with `LICENSE` and `NOTICE` files declared in the distribution metadata [S14].

**Process and service prerequisites.** A minimal Airflow 3 deployment requires a scheduler (the executor runs inside the scheduler process), a DAG processor that always runs as a standalone process, a DAG bundle, an API server, and a metadata database; workers, triggerer and plugins are optional [S16]. The statically combined `LocalKubernetesExecutor`/`CeleryKubernetesExecutor` are no longer supported from 3.0.0 [S17]. **D:** "All the components are Python applications" deployable on separate hosts with separate security perimeters [S16] — the platform's host-service model can therefore place them independently, which is an interpretation of the documented deployment guidance, not a tested topology.

**Metadata database.** **D:** supported engines are PostgreSQL 14, 15, 16, 17, 18; MySQL 8.0, 8.4 and Innovation; SQLite 3.15.0+ for development only [S15]. **L:** "we DO NOT support MariaDB as a backend for Airflow", with index-handling and migration differences called out explicitly [S15]. **D:** psycopg3 is the default sync and async driver, `psycopg2` requires an explicit URL and the provider `[psycopg2]` extra, and PgBouncer is recommended for production PostgreSQL [S15]. This is the Airflow-side constraint that interacts with `ODH-IMPL-004`'s dual PostgreSQL/MySQL management backend, but it constrains Airflow's own metadata database only — the management-backend decision is separate and untouched here.

**Executor choice for a batch path.** LocalExecutor is the default and runs tasks inside the scheduler, documented as suitable for "small, single-machine production installations" [S17]. CeleryExecutor requires an external broker — RabbitMQ, Redis or Redis Sentinel — plus the corresponding client libraries, and Airflow recommends a database-backed result backend and a `visibility_timeout` exceeding the longest task [S18]. **L:** on Redis and SQS, tasks longer than the visibility timeout are redelivered while still running, which matters for long Spark submissions [S18].

**Spark submission (provider 6.3.5).** **D:** `SparkSubmitOperator` "uses the `spark-submit` script", the connection host may be `local`, `yarn` or a URL, and the "Spark binary" field accepts only `spark-submit`, `spark2-submit` or `spark3-submit` [S20, S21]. **D:** YARN cluster mode can track the application through the ResourceManager REST API with `yarn_track_via_rm_api=True` and `yarn_resourcemanager_webapp_address`, and "For Kerberized clusters, install `requests-kerberos` in the Airflow environment"; durable task execution "requires Airflow 3.3+ (`task_state_store` support)" [S20]. **E:** provider 6.3.5 declares `pyspark-client>=4.0.0` and `apache-airflow>=2.11.0` as its floors [S19], so the provider installs a Spark **4** client library while the R1 batch path submits to a Spark **3.5.x** cluster per the sibling anchor study. No source examined documents that combination as tested; it is an inference risk for the pin, not a documented incompatibility.

**PostgreSQL provider 7.1.2.** Minimum Airflow `>=2.11.0`; requires `psycopg[binary]` `>=3.2.9` (and `>=3.3.3` on Python 3.14), `psycopg2-binary` and `asyncpg>=0.30.0`; official sdist and wheel are published under `downloads.apache.org` with `.asc` and `.sha512` [S22]. **D:** the provider is a Python-only artifact, so architecture coverage follows the CPython wheel set rather than any native build.

## 4. Apache Ranger 2.9.0

**Release identity.** 2.9.0 is current: 2026-08-08 per the project release notes, which also record 2.8.0 at 2026-02-26 and 2.7.0 at 2025-07-30 [S23, S24]. Release branches are named `ranger-<minor>` (for example `ranger-2.9`) and every release since 0.7.1 is tagged `release-ranger-<version>` [S25]. **Missing evidence:** no upstream EOL or per-branch support-window policy was found.

**Are binaries published, or is a source build required?** **D:** both. The 2.9.0 distribution directory contains the source `apache-ranger-2.9.0.tar.gz` plus `services/`, `plugins/` and `tools/` subdirectories [S26]. `services/` holds `admin`, `kms`, `pdp`, `tagsync`, `usersync` [S28]; plugins are published as per-component binary tarballs for `atlas`, `elasticsearch`, `hbase`, `hdfs`, `hive`, `kafka`, `knox`, `kylin`, `ozone`, `presto`, `schema-registry`, `solr`, `sqoop`, `storm`, `trino`, `yarn` [S25]. The project states that binary tarballs "have been published for 2.6.0 and later", with the `pdp` service and the `trino` plugin added in 2.9.0 [S25]. **D:** the published Trino plugin tarball is `ranger-2.9.0-trino-plugin.tar.gz`, 113 MB, with `.asc` and `.sha512` [S27] — a material redistribution-weight fact for a bundle.

**Verification material.** Each published file has a detached OpenPGP `.asc`, the source tarball additionally has `.sha256`, and checksums/signatures "must always be fetched from the ASF servers ... not from a mirror"; keys are in the project `KEYS` file [S25, S26, S27]. Docker Hub images are explicitly "not signed" and are documented as evaluation/development only, with well-known default passwords [S25, S31].

**Java requirement — two different answers.** The build-from-source documentation requires **JDK 17** and Maven 3.6.3 or newer [S25, S33]. The 2.9.0 release-notes component table records "Java: JDK 8" as the version the release was built and tested with [S24], and the tagged `pom.xml` sets `java.version.required=1.8` and compiles with `javac.source/target=1.8` [S29], while `install.properties` sets `JAVA_VERSION_REQUIRED='1.8'` for the admin installer [S30]. Reading these together (researcher interpretation): the *artifact* is Java 8 bytecode with a Java 8 runtime floor, and JDK 17 is a build-time requirement of the current documentation, not a runtime floor. This must not be collapsed into "Ranger requires Java 17".

**Plugins and placement.** Plugin artifacts exist per component [S25]; the enforcement point is the host service, not Ranger Admin. The Hive plugin is deployed into HiveServer2 and the Trino integration runs as Trino's own access-control plugin [S8] — the placement detail for each remaining plugin was not re-verified in this pass and the sibling interoperability study covers Hive/HDFS/Ozone placement [lakehouse-core-interoperability.md].

**Policy store.** **D:** `DB_FLAVOR` accepts `MYSQL|ORACLE|POSTGRES|MSSQL|SQLA` (SQL Anywhere), with per-flavour schema scripts shipped in the installer [S30]. **D, tested set:** the release was built and tested with MariaDB 10.7.3, PostgreSQL 13.16 and Oracle 23.6 [S24]. **Interpretation:** "tested with" is narrower than "supported flavour", and MySQL/MSSQL/SQL Anywhere appear as supported flavours without a recorded tested version. Note this is *Ranger's* store, not the Airflow metadata store and not the platform management database.

**Audit store.** **D:** the fresh-install default access-audit store is Solr [S24], tested with Solr 8.11.3 [S24]; `install.properties` documents `audit_store` values for Solr, Elasticsearch, OpenSearch and CloudWatch Logs, with Solr collection/ ZooKeeper connection properties [S30]; the Trino integration additionally documents Solr, HDFS, Log4J, Elasticsearch and S3 destinations [S8]. **L / operational:** the Solr path carries a ZooKeeper dependency, and no `apache/ranger-zk:2.9.0` tag was published for that release [S25]. Embedded Tomcat is 9.0.115 [S24]. Admin scripts and tools need Python 3.10+, the PyPI `apache-ranger` client requires Python 3.13+, and the Performance Analyser supports Python 3.11 [S24].

**Architecture coverage.** **Missing evidence:** no Ranger page examined states a supported CPU-architecture matrix; the artifacts are JVM bytecode plus per-component tarballs. Do not claim architecture coverage for Ranger beyond "runs on a JDK".

**License.** Apache-2.0; each artifact's `LICENSE` and `NOTICE` "list the terms of the bundled third-party components" [S25]. Bundled third-party inventory therefore varies per plugin tarball and is not uniform across the Ranger deliverables.

**Interaction with the Trino pin.** Ranger's Trino plugin is built against `trino-spi` 451 [S29]; Trino 484 requires Java 25 at runtime [S3], which can load Java 8 bytecode but says nothing about SPI compatibility. **E:** Trino 484 + Ranger 2.9.0 plugin remains an untested combination; the documented constraint is only "Ranger 2.5.0 and greater include the required Trino service definition" [S8].

## 5. FreeIPA 4.13.x and its companions on enterprise Linux

**Release identity.** FreeIPA 4.13.5 is the current patch, tagged and released 2026-11-09; the 4.13 series began with 4.13.0 on 2025-12-04, followed by 4.13.1 (2026-01-16), 4.13.2 (2026-07-16), 4.13.3 (2026-08-19) and 4.13.4 (2026-09-07) [S35, S36]. 4.13.5 is described as a stabilization release carrying two CVE fixes (a client-side open redirect and an unauthenticated DoS in session endpoints) [S34]. **D:** the upstream project's delivery model is distribution packaging first — "Releases in OS Distributions ... the safest option" — with a PoC container and source tarballs as secondary streams [S37].

**Artifact form and verification.** Upstream publishes `freeipa-4.13.5.tar.gz` (47 MiB) with a detached `.asc`, signed by key `359FAF777296F653`, on Codeberg [S36], and documents a release-signature verification procedure [S37]. **L:** there is no upstream binary distribution; any offline bundle must mirror the distribution's RPM closure.

**Supported server platforms.** The project states "Currently, we support *Fedora* and *Red Hat Enterprise Linux*", with a static hostname and sane DNS resolution as prerequisites [S38]. **Interpretation:** RHEL rebuilds (Rocky, Alma) are not named in that sentence; they are the same packaging lineage and do in fact ship the packages, but "supported by the FreeIPA project" should not be extrapolated to them without an explicit source.

**Packaged versions in the candidate EL lines.** Observed in Rocky Linux repository listings (x86_64):

| Component | EL9 (Rocky 9 AppStream) | EL10 (Rocky 10 AppStream) |
| --- | --- | --- |
| FreeIPA server | `ipa-server-4.13.4-1.el9_9.1` (2026-11-12) [S40] | `ipa-server-4.13.4-1.el10_3.1` (2026-11-11) [S41] |
| 389-ds-base | `2.9.0-5.el9_9` (2026-09-30) [S42] | `3.3.0-5.el10_3` (2026-09-29) [S43] |
| BIND | `9.16.50-12.el9_9.1` [S44] | `9.18.33-30.el10_3.1` [S45] |
| bind-dyndb-ldap | `11.11-4.el9` [S44] | `11.11-2.el10` [S45] |
| certmonger | `0.79.21-1.el9` [S46] | `0.79.21-1.el10` [S47] |

**D:** `ipa-server`, `ipa-client`, `ipa-server-dns`, `ipa-server-trust-ad` and the SELinux subpackages are all present in both lines [S40, S41]. The 389-ds major jump (2.9 → 3.3) and the BIND major jump (9.16 → 9.18) between EL9 and EL10 are the largest version discontinuities inside this closure.

**Package closure and version floors, from the tagged spec.** The 4.13.5 spec pins, for RHEL builds: `ds_version` 2.7.0-7 on EL9 and 3.1.3-5 on EL10; `bind_version` 9.11.20-6 below EL10 and 9.18.33-3 on EL10; `certmonger_version` 0.79.21-1; `pki_version` 11.7.0 (Dogtag); `krb5_version` 1.20.1-1; `sssd_version` 2.9.0; `samba_version` 4.24.3-1 [S39]. `ipa-server-dns` requires `bind-dyndb-ldap >= 11.11` plus `bind`, `bind-utils` and `bind-dnssec-utils`, and `ipa-server` is the metapackage that pulls the server role [S39]. **Interpretation:** the shipped EL9/EL10 versions in the table above all satisfy those floors, so the packaging floor is not the binding constraint; the EL-line choice is.

**Kerberos and identity role.** FreeIPA is the integrated directory plus KDC plus CA plus DNS role: the closure includes `krb5-server`/KDC libraries, 389-ds as the LDAP store, Dogtag PKI as the CA, BIND with `bind-dyndb-ldap` for integrated DNS, certmonger for certificate lifecycle, and SSSD on clients [S38, S39]. **D:** the spec's `ipa-server-dns` requires `bind-dnssec-utils` "required by the OpenDNSSEC integration" [S39]. Ports were not re-verified from a primary page in this pass; the Quick Start only documents opening firewall services for Kerberos, HTTP, HTTPS, DNS, NTP and LDAP [S38]. **Missing evidence:** an authoritative port/`firewalld` list from the FreeIPA or Red Hat documentation was not fetched here.

**License and redistribution constraints.** FreeIPA is `GPL-3.0-or-later` [S39]; 389-ds-base is GPLv3-or-later with an OpenSSL-linking additional permission [S48]; BIND 9 is MPL-2.0 [S49]. **Interpretation, not clearance:** shipping these as part of a binary distribution triggers corresponding-source and notice obligations under those licenses; that is a documented license fact, not a legal conclusion, and certmonger's license identifier was not verified in this pass.

## 6. Candidate pins and the facts that constrain them

These are alternatives for decision #24 to weigh. **No pin is chosen here**, and none of these is a support promise.

**Trino.**
- Candidate A: **484** tarball (`trino-server-484.tar.gz`) with the bundled `trino-ranger` plugin [S3, S10].
- Candidate B: **484** `trino-server-core-484.tar.gz` plus explicitly selected connector plugins, if a minimal payload is preferred [S3].
- Candidate C: **483** (2026-07-17) only if 484 proves unworkable; note no maintenance policy exists to make an older line a supported choice [S1, S5].
- Constraining facts: Java 25.0.1+ only, Temurin-tested [S3, S4]; amd64/aarch64 supported, ppc64le experimental [S4]; Iceberg v3 experimental and encrypted-table writes unsupported [S6]; Hive connector needs HMS and storage but no Hive execution stack [S7]; no documented checksum/signature material for Trino artifacts was found [S3, S5]; the Ranger plugin SPI mismatch at 451 vs 484 [S29, S8]; Ranger needs an external audit store [S8].

**Airflow.**
- Candidate A: **3.4.0** with `apache-airflow-core==3.4.0`, `apache-airflow-task-sdk==1.4.0`, `apache-airflow-providers-apache-spark==6.3.5`, `apache-airflow-providers-postgres==7.1.2`, installed against `constraints-3.4.0` [S13, S14, S19, S22].
- Candidate B: a later 3.4.x patch when one is published — none was observed on the research date [S11, S12].
- Candidate C: no viable older series: 2.11.2 is EOL as of 2026-04-22 [S11].
- Constraining facts: Python 3.11–3.14 only [S14]; PostgreSQL 14–18 or MySQL 8.0/8.4, with MariaDB explicitly unsupported [S15]; the scheduler/API-server/DAG-processor/DB component set [S16]; executor choice decides whether a broker (RabbitMQ/Redis) enters the closure [S18]; the provider's `pyspark-client>=4.0.0` floor against a Spark 3.5 cluster is an untested combination [S19]; PyPI artifacts carry digests but no OpenPGP signature, so signed verification must come from the ASF distribution [S14, S22].

**Ranger.**
- Candidate A: **2.9.0 published binary tarballs** — `admin`, `usersync`, `tagsync`, `pdp`, plus the `hive`, `hdfs` and `trino` plugin tarballs [S25, S26, S27, S28].
- Candidate B: **2.9.0 built from tag `release-ranger-2.9.0`** with Maven 3.6.3+ on JDK 17, producing the same archive names [S25, S29].
- Candidate C: **2.8.0** (2026-02-26) if 2.9.0's new `pdp`/`trino` artifacts prove unsuitable; note the Trino plugin and `pdp` service only entered in 2.9.0 [S23, S25].
- Constraining facts: runtime floor is Java 8 bytecode while the build docs require JDK 17 [S24, S25, S29, S30]; policy-store flavour list vs tested database versions differ [S24, S30]; Solr is the fresh-install default audit store and brings a ZooKeeper dependency [S24, S25, S30]; no published architecture matrix [missing]; no EOL policy [missing]; the 113 MB Trino plugin tarball is a payload-size fact [S27]; the two official download pages disagree about whether binary tarballs exist at all (see **Contradictions**).

**FreeIPA.**
- Candidate A: **EL9 packaging** — `ipa-server` 4.13.4 with 389-ds-base 2.9.0, BIND 9.16.50, certmonger 0.79.21 [S40, S42, S44, S46].
- Candidate B: **EL10 packaging** — `ipa-server` 4.13.4 with 389-ds-base 3.3.0, BIND 9.18.33, certmonger 0.79.21 [S41, S43, S45, S47].
- Candidate C: upstream **4.13.5 source tarball** built locally, which requires reproducing the whole distribution closure and is not the project's recommended delivery stream [S37, S39].
- Constraining facts: GPL-3.0-or-later with MPL-2.0 (BIND) and GPLv3+ (389-ds) companions, so corresponding-source obligations apply to a redistributed bundle [S39, S48, S49]; the project names only Fedora and RHEL as supported server platforms [S38]; the 389-ds 2.9→3.3 and BIND 9.16→9.18 jumps make EL9 and EL10 non-equivalent closures [S42, S43, S44, S45]; no upstream binaries, so the offline closure is a distro-repository mirror [S37].

**Cross-item constraint that spans all four.** FreeIPA, Ranger, Trino and Airflow each need a different JVM/Python baseline — Java 25 for Trino, Java 8-target bytecode for Ranger, CPython 3.11–3.14 for Airflow, and distribution Python plus JDK for FreeIPA tooling [S3, S29, S14, S39]. Any single "platform JVM" or "platform Python" assumption is contradicted by at least one of these documented requirements.

## 7. Bounded follow-up validation

Not performed here, and each would be a future experiment rather than a research task:

1. **Trino artifact verification:** confirm whether checksums/signatures exist for `trino-server-484.tar.gz`, `trino-cli-484` and `trino-jdbc-484.jar`, since the documentation pages examined do not publish any.
2. **Ranger→Trino compatibility:** determine whether the bundled `trino-ranger` module or the standalone `ranger-2.9.0-trino-plugin` is the supported delivery for Trino 484, given the plugin's `trino-spi` 451 build.
3. **Ranger runtime on a modern JDK:** establish which JDK the Ranger Admin service is actually expected to run on, given Java 8 bytecode versus a JDK 17 build requirement.
4. **Airflow Spark provider against Spark 3.5:** verify that provider 6.3.5 with `pyspark-client>=4.0.0` submits correctly to a Spark 3.5.x YARN cluster.
5. **FreeIPA on RHEL rebuilds:** obtain explicit project or vendor statements covering Rocky/Alma as server platforms, and an authoritative port list.

## Contradictions

1. **Ranger artifact form.** The new documentation site states that sources, per-service/plugin binary tarballs, Docker images and Maven artifacts are all published [S25], and the ASF download directory confirms `services/`, `plugins/` and `tools/` trees with binary tarballs [S26, S27, S28]. The older `ranger.apache.org/download.html` page lists only `apache-ranger-2.9.0.tar.gz` with `.asc`/`.sha512` and no separate binary tarballs. The Apache Release Catalog (ATR) further labels some tarballs inconsistently — for example it marks `ranger-2.9.0-admin.tar.gz` and `ranger-2.9.0-trino-plugin.tar.gz` as "source" in one column and "binary" in another [S32]. Recorded, not resolved: the "are binaries published" question must be answered from the `downloads.apache.org` directory itself, which does contain them.
2. **Ranger Java requirement.** "JDK 17" (build documentation) [S25, S33] versus "JDK 8" (release-notes tested-components table) [S24] versus `java.version.required=1.8` and `javac.source/target=1.8` in the tagged `pom.xml` [S29] versus `JAVA_VERSION_REQUIRED='1.8'` in `install.properties` [S30]. The most defensible reading is build-time 17 with Java 8 bytecode and an 8 runtime floor, but the upstream documents contradict each other and this is labeled accordingly.
3. **Ranger 2.9.0 release date.** 2026-08-08 in the project release notes [S24]; 2026-08-05 in ASF release-catalog metadata and in the `downloads.apache.org` directory timestamps [S26, S32]. Probably "voted/announced" versus "staged on the mirror"; unverified.
4. **FreeIPA 4.13.0 date.** The Codeberg tag is timestamped 2025-12-04 [S35]; a maintainer's public post says "Friday, December 5th". The tag timestamp is used here.
5. **Airflow version state.** The lifecycle table's State column reads "Maintenance" for the 3 line while the release notes present 3.4.0 as the current stable release [S11, S12]. Both are upstream statements; the table does not explain what "Maintenance" excludes.

## Missing evidence

- **Trino maintenance policy:** no primary statement of LTS, support windows or older-release maintenance was located [S5].
- **Trino verification material:** no checksum/signature files documented for the 484 server, CLI or JDBC artifacts [S3, S5].
- **Trino CLI architecture coverage:** the CLI page examined does not state per-architecture binaries [S5].
- **Ranger architecture matrix and EOL policy:** not published in the pages examined.
- **Ranger plugin placement per component:** verified only for Trino (Trino's own plugin) in this pass; Hive/HDFS/Ozone placement relies on the sibling interoperability study.
- **Ranger policy-store tested versions for MySQL/MSSQL/SQL Anywhere:** the flavour list and the tested-versions table do not overlap completely [S24, S30].
- **AlmaLinux and RHEL-subscription packaging, and non-x86_64 architectures:** not checked; Rocky Linux x86_64 listings are the only packaging evidence used [S40–S47].
- **FreeIPA port/firewalld requirements and `certmonger` license identifier:** not verified from primary sources.
- **Airflow 3.3.x patch identities:** not verified, so no same-series fallback pin can be named yet.
- **Trino 484 behaviour-change list:** not read in full; the release-notes page was consulted only for its identity and date [S2].

## Primary-source bibliography

All sources were retrieved on the research date. Tags, commits and version paths identify the evidence examined; `/docs/current/` and `/stable/` are rolling paths and were resolved to the versions stated above.

- **S1:** [Trino release notes index](https://trino.io/docs/current/release.html).
- **S2:** [Trino 484 release notes](https://trino.io/docs/current/release/release-484.html).
- **S3:** [Deploying Trino 484 (OS, Java 25, tarballs, ulimits)](https://trino.io/docs/current/installation/deployment.html).
- **S4:** [Trino 484 `TrinoSystemRequirements.java` (Java and OS architecture checks)](https://github.com/trinodb/trino/blob/484/core/trino-main/src/main/java/io/trino/server/TrinoSystemRequirements.java).
- **S5:** [Trino download page (484 artifacts, container, CLI, JDBC)](https://trino.io/download.html); [Trino 484 CLI documentation](https://trino.io/docs/current/client/cli.html).
- **S6:** [Trino 484 Iceberg connector](https://trino.io/docs/current/connector/iceberg.html).
- **S7:** [Trino 484 Hive connector](https://trino.io/docs/current/connector/hive.html).
- **S8:** [Trino 484 Ranger access control](https://trino.io/docs/current/security/ranger-access-control.html).
- **S9:** [Trino `LICENSE` at tag 484](https://github.com/trinodb/trino/blob/484/LICENSE).
- **S10:** [Trino 484 `plugin/` tree, including `trino-ranger`](https://github.com/trinodb/trino/tree/484/plugin).
- **S11:** [Airflow supported versions and lifecycle](https://airflow.apache.org/docs/apache-airflow/stable/installation/supported-versions.html).
- **S12:** [Airflow 3.4.0 release notes](https://airflow.apache.org/docs/apache-airflow/stable/release_notes.html).
- **S13:** [Airflow 3.4.0 GitHub release (PyPI, docs, image, `constraints-3.4.0`)](https://github.com/apache/airflow/releases/tag/3.4.0).
- **S14:** [PyPI metadata for `apache-airflow` 3.4.0](https://pypi.org/pypi/apache-airflow/3.4.0/json) — Python range, classifiers, license expression, wheel/sdist digests, `has_sig: false`, `apache-airflow-core`/`task-sdk` pins.
- **S15:** [Airflow: Set up a Database Backend](https://airflow.apache.org/docs/apache-airflow/stable/howto/set-up-database.html).
- **S16:** [Airflow components overview](https://airflow.apache.org/docs/apache-airflow/stable/core-concepts/overview.html).
- **S17:** [Airflow executor concepts](https://airflow.apache.org/docs/apache-airflow/stable/core-concepts/executor/index.html).
- **S18:** [Celery executor (broker, result backend, visibility timeout)](https://airflow.apache.org/docs/apache-airflow-providers-celery/stable/celery_executor.html).
- **S19:** [PyPI project page for `apache-airflow-providers-apache-spark` 6.3.5](https://pypi.org/project/apache-airflow-providers-apache-spark/).
- **S20:** [Spark provider operators: `SparkSubmitOperator`, YARN tracking, Kerberos](https://airflow.apache.org/docs/apache-airflow-providers-apache-spark/stable/operators.html).
- **S21:** [Spark Submit connection (host `local`/`yarn`, allowed spark binaries)](https://airflow.apache.org/docs/apache-airflow-providers-apache-spark/stable/connections/spark-submit.html).
- **S22:** [`apache-airflow-providers-postgres` 7.1.2 index (requirements, ASF sdist/wheel with `.asc`/`.sha512`)](https://airflow.apache.org/docs/apache-airflow-providers-postgres/stable/index.html).
- **S23:** [Apache Ranger releases index](https://apache.github.io/ranger/release-notes/).
- **S24:** [Apache Ranger 2.9.0 release notes (component versions, audit-store default, artifacts)](https://apache.github.io/ranger/release-notes/2.9.0/).
- **S25:** [Download and verify (Ranger artifact forms, signatures, Docker, Maven, branches, source build)](https://apache.github.io/ranger/release-notes/download/).
- **S26:** [ASF Ranger 2.9.0 distribution directory](https://downloads.apache.org/ranger/2.9.0/).
- **S27:** [Ranger 2.9.0 Trino plugin tarball with `.asc` and `.sha512`](https://downloads.apache.org/ranger/2.9.0/plugins/trino/).
- **S28:** [Ranger 2.9.0 services directory (`admin`, `kms`, `pdp`, `tagsync`, `usersync`)](https://downloads.apache.org/ranger/2.9.0/services/).
- **S29:** [Ranger `pom.xml` at tag `release-ranger-2.9.0` (Java 1.8, Maven 3.6.3, `trino.version` 451)](https://github.com/apache/ranger/blob/release-ranger-2.9.0/pom.xml); [Trino plugin module `pom.xml`](https://github.com/apache/ranger/blob/release-ranger-2.9.0/plugin-trino/pom.xml).
- **S30:** [Ranger `install.properties` at tag `release-ranger-2.9.0` (DB flavours, audit stores, Java version)](https://github.com/apache/ranger/blob/release-ranger-2.9.0/security-admin/scripts/install.properties).
- **S31:** [Getting started with Ranger (Docker evaluation only, dependent services)](https://apache.github.io/ranger/getting-started/install/).
- **S32:** [Apache Release Catalog: Ranger 2.9.0 artifact list and metadata](https://release-catalog.apache.org/ranger/2.9.0/index.html).
- **S33:** [Ranger project README on ASF Git (build requirements: JDK 17, Maven 3.6.3+)](https://apache.googlesource.com/ranger/); [legacy Ranger download page, source tarballs only](https://ranger.apache.org/download.html).
- **S34:** [FreeIPA 4.13.5 release notes](https://www.freeipa.org/release-notes/4-13-5.html).
- **S35:** [FreeIPA tags with timestamps (4.13.0 through 4.13.5)](https://codeberg.org/freeipa/freeipa/tags).
- **S36:** [FreeIPA releases (signed `freeipa-4.13.5.tar.gz` + `.asc`)](https://codeberg.org/freeipa/freeipa/releases).
- **S37:** [FreeIPA Downloads (distribution streams, container PoC, sources, release verification)](https://www.freeipa.org/Downloads).
- **S38:** [FreeIPA Quick Start Guide (supported platforms, hostname/DNS prerequisites, firewall services)](https://www.freeipa.org/page/Quick_Start_Guide).
- **S39:** [`freeipa.spec.in` at tag `release-4-13-5` (license, version floors, subpackage requirements)](https://github.com/freeipa/freeipa/blob/release-4-13-5/freeipa.spec.in).
- **S40:** [Rocky Linux 9 AppStream `Packages/i/` listing, `ipa-*` 4.13.4-1.el9_9.1](https://dl.rockylinux.org/pub/rocky/9/AppStream/x86_64/os/Packages/i/).
- **S41:** [Rocky Linux 10 AppStream `Packages/i/` listing, `ipa-*` 4.13.4-1.el10_3.1](https://dl.rockylinux.org/pub/rocky/10/AppStream/x86_64/os/Packages/i/).
- **S42:** [Rocky Linux 9 AppStream `Packages/3/`, `389-ds-base-2.9.0-5.el9_9`](https://dl.rockylinux.org/pub/rocky/9/AppStream/x86_64/os/Packages/3/).
- **S43:** [Rocky Linux 10 AppStream `Packages/3/`, `389-ds-base-3.3.0-5.el10_3`](https://dl.rockylinux.org/pub/rocky/10/AppStream/x86_64/os/Packages/3/).
- **S44:** [Rocky Linux 9 AppStream `Packages/b/`, `bind-9.16.50-12.el9_9.1`, `bind-dyndb-ldap-11.11-4.el9`](https://dl.rockylinux.org/pub/rocky/9/AppStream/x86_64/os/Packages/b/).
- **S45:** [Rocky Linux 10 AppStream `Packages/b/`, `bind-9.18.33-30.el10_3.1`, `bind-dyndb-ldap-11.11-2.el10`](https://dl.rockylinux.org/pub/rocky/10/AppStream/x86_64/os/Packages/b/).
- **S46:** [Rocky Linux 9 AppStream `Packages/c/`, `certmonger-0.79.21-1.el9`](https://dl.rockylinux.org/pub/rocky/9/AppStream/x86_64/os/Packages/c/).
- **S47:** [Rocky Linux 10 AppStream `Packages/c/`, `certmonger-0.79.21-1.el10`](https://dl.rockylinux.org/pub/rocky/10/AppStream/x86_64/os/Packages/c/).
- **S48:** [389-ds-base `LICENSE` (GPLv3-or-later with OpenSSL additional permission)](https://github.com/389ds/389-ds-base/blob/main/LICENSE).
- **S49:** [BIND 9 `LICENSE` (Mozilla Public License 2.0)](https://gitlab.isc.org/isc-projects/bind9/-/raw/main/LICENSE).
