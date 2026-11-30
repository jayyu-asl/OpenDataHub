# Linux operating-system and CPU-architecture envelope for the R1 host-service stack

**Research date:** 2026-11-30 (environment clock). **Context:** [Establish the viable Linux OS and architecture envelope for the R1 stack](https://github.com/jayyu-asl/OpenDataHub/issues/38), prerequisite fact-gathering for [Choose the Batch Lakehouse & HA artifact, runtime, and OS baseline](https://github.com/jayyu-asl/OpenDataHub/issues/24); scope taken from `PRD.md` (`ODH-TOPO-001`, `ODH-TOPO-006`, `ODH-DIST-002`, `ODH-SUP-001`) in this worktree.

## Scope and evidence standard

This is a public-primary-source, documentation and package-metadata study, **not a tested deployment matrix**. No host was installed, no package resolved on a real system, no binary executed, and no cross-architecture build performed. Every version, date and architecture statement below is cited to the page or index where it was observed; vendor pages are rolling material and were read at the research date, so a number quoted here is a snapshot, not a guarantee.

Three evidence labels are used. **D** means the artifact's own documentation, release assets or package metadata state the capability or the limitation. **L** means an explicit upstream or vendor limitation relevant to the candidate stack. **E** means a combination that is not established either way and would need an experiment; an **E** is never a claim of failure.

Two restrictions bound the reading. First, no OS baseline is chosen and no architecture is recommended; issues #24 and the R1 version map own that decision. Second, only the enterprise Linux lines named in the ticket are in scope: RHEL 9, RHEL 10, Rocky Linux 9/10 and AlmaLinux 9/10. Debian/Ubuntu, SUSE, Amazon Linux, CentOS Stream, container base images and Kubernetes node OSes were not surveyed and are not evidence here.

Version anchors are the candidate R1 stack already used by this repository's research, not a release BOM: Hadoop 3.4.2, Hive/HMS 4.0.1, Spark 3.5.6, Trino 484, Airflow 3.4.0, Ranger 2.9.0, with PostgreSQL/MySQL, FreeIPA, ZooKeeper and the Prometheus/Alertmanager/Grafana/Loki/Alloy observability set as named in the ticket. Where an anchor's own documentation does not state something, the gap is recorded rather than filled from general knowledge. Some observations (for example the exact contents of an upstream aarch64 tarball, or the status of a RHEL 10.0 defect after that release) are explicitly marked as unverified.

## 1. Enterprise Linux baselines: lifecycle and platform floors

**D:** Red Hat publishes one ten-year life cycle per major version with a Full Support phase, a Maintenance Support phase and an Extended Life Cycle phase, and states that all future dates are approximations subject to change. [S1, S2]

| Baseline | First GA | Full / active support ends | Maintenance / security ends | Extended phase | Observed platform floor |
| --- | --- | --- | --- | --- | --- |
| RHEL 9 | 2022-05-18 | 2027-05-31 | 2032-05-31 | 2032-06-01 → 2036-05-31 | kernel 5.14; x86-64-v2, ARMv8.0-A [S1, S2, S7] |
| RHEL 10 | 2025-05-20 | 2030-05-31 | 2035-05-31 | 2035-06-01 → 2039-05-31 | kernel 6.12.0; x86-64-**v3**, ARMv8.0-A [S1, S2, S4, S9] |
| AlmaLinux 9 | 2022-05-26 | 2027-05-31 | 2032-05-31 | — | kernel 5.14.0-741.22.1.el9_9; glibc 2.34-290; systemd 252-79 [S13, S14] |
| AlmaLinux 10 | 2025-05-27 | 2030-05-31 | 2035-05-31 | — | kernel 6.12.0-55.9.1.el10_0; glibc 2.39 [S12, S14] |
| Rocky Linux 9 | 2022-07-14 | 2027-05-31 | 2032-05-31 | — | not stated on the page read [S15] |
| Rocky Linux 10 | 2025-06-11 | 2030-05-31 | 2035-05-31 | — | not stated on the page read [S15] |

Toolchain and init floors differ materially between the majors. **D:** RHEL 10.0 documents GCC 14.2, glibc 2.39, binutils 2.41; RHEL 9's system toolchain is glibc 2.34 with OpenSSL provided at 3.0.1 in 9.0. [S4, S8] **D:** the systemd shipped in RHEL 10 is version 257 (`systemd-257-33.el10` errata, built for x86_64, aarch64, ppc64le and s390x); the AlmaLinux 9.9 rebuild ships systemd 252. [S11, S13] **D:** RHEL 10.1 documentation describes OpenSSL 3.5 and its post-quantum algorithm support; the RHEL 10.0 note only describes OpenSSL 3.x feature work, so the exact 10.0 package version was not confirmed in this pass. [S10]

**The CPU-baseline change is the sharpest difference between the two majors.** RHEL 9 supports "AMD and Intel 64-bit architectures (x86-64-v2)"; RHEL 10, 10.1 and 10.3 all state **x86-64-v3** as the minimum, alongside ARMv8.0-A, POWER and Z. [S7, S4, S9] **D (rebuild's own words):** AlmaLinux 10 warns that "RHEL is increasing the architecture version baseline to `v3` dropping support for numerous older CPUs (and some newer ones)", ships v3 binaries by default, and offers an x86-64-v2 build "ONLY for older hardware", noting that "All 3rd party packages for RHEL10 will target x86-64-v3" and that a v2 install is only suitable where the OS package set suffices or the user rebuilds extra packages. [S12] That is a documented platform consequence, not a packaging preference: any platform-built RPM for RHEL 10 inherits the v3 baseline.

**D:** RHEL 10 also removed 32-bit userspace content; AlmaLinux 10 states "there are no longer 32-bit (i686 architecture) packages". [S12] **D:** aarch64 is a first-class architecture on both majors, with an additional optional 64k-page-size kernel on RHEL 9.2+ and RHEL 10, alongside the default 4k kernel. [S4, S9]

**Packaging-model change.** **D:** "In RHEL 10, Red Hat does not intend to provide any Application Streams that use modularity as the packaging technology and, therefore, no modular content is being distributed with RHEL 10"; versioned runtimes arrive as ordinary RPMs installed with `dnf install`. RHEL 9 retains modules, and RHEL 9 rebuild documentation still describes `dnf module enable …:stream`. [S5, S4, S13] For a disconnected closure this changes what has to be mirrored: RHEL 9 requires module metadata plus stream packages for PostgreSQL/MySQL, RHEL 10 does not.

## 2. Runtime and package availability inside the operating system

Red Hat publishes per-Application-Stream release **and retirement** dates, which is the decisive input for a multi-year release baseline. All rows below are **D** from that page. [S3]

| Runtime | RHEL 9 streams (retirement) | RHEL 10 streams (retirement) |
| --- | --- | --- |
| OpenJDK | 1.8.0 (Nov 2026); 11 (retired Oct 2024); 17 (Dec 2027); 21 (Dec 2029); 25 (Dec 2030, from 9.7) | **21 only from 10.0** (Dec 2029); 25 (Dec 2030, from 10.1) — no 8, 11 or 17 |
| Python 3 | 3.9 (full life); 3.11 (May 2026); 3.12 (Apr 2027); 3.14 (May 2029) | 3.12 (full life); 3.14 (May 2029, from 10.2) |
| PostgreSQL | 13 (full life); 15 (Nov 2028); 16 (May 2029); 18 (Nov 2030, from 9.8) | 16 (full life); 18 (Nov 2030, from 10.2) |
| MySQL | 8.0 (Apr 2026); 8.4 (Apr 2029, from 9.6) | 8.4 (May 2029) |
| MariaDB (context only) | 10.5 (full life); 10.11 (May 2028); 11.8 (Sep 2028) | 10.11 (full life); 11.8 (Sep 2028, from 10.2) |

**L (Red Hat's own statement):** a Red Hat solution article records that "Red Hat Enterprise Linux 10 system is missing OpenJDK Headless versions (JDK8, 11, 17) … Only JDK 21 is available in the Red Hat 10 OpenJDK Headless repository". [S6] The stream table independently shows only OpenJDK 21 and 25 for RHEL 10. [S3] Consequence, as **interpretation**: on RHEL 10 there is no OS-packaged JDK 8, 11 or 17 at any point in the life cycle, and on RHEL 9 the JDK 8 stream retires in November 2026 — i.e. at the research date — while JDK 17 retires December 2027, five years before RHEL 9's own end of maintenance.

**D:** RHEL 10.0 additionally lists the database servers it ships (MariaDB 10.11, MySQL 8.4, PostgreSQL 16) and the dynamic languages (Python 3.12, Ruby 3.3, Node.js 22, Perl 5.40, PHP 8.3). [S4] Note the PRD boundary that "MySQL does not imply MariaDB", so the presence of MariaDB does not substitute for a MySQL stream. [PRD `ODH-IMPL-004`]

**Native and security libraries.** The stack's classical prerequisites are krb5, cyrus-sasl, OpenSSL 3 and the native compression libraries. OpenSSL 3 is documented on both majors (3.0.1 at RHEL 9.0; 3.5 described at RHEL 10.1). [S8, S10] For the rest, this pass confirmed **only** the following, and does not claim a verified version table:

- **D:** Hadoop no longer requires OS-level LZ4/Snappy native libraries: "For LZ4 and Snappy compression codec, Hadoop now moves to use lz4-java and snappy-java instead of requiring the native libraries of these to be installed on the systems running Hadoop" (3.3.4 release overview). [S20] This removes snappy/lz4 from the OS closure for Hadoop's own codecs.
- **D:** building Hadoop native code needs zlib, cyrus-sasl, OpenSSL and (optionally) snappy/zstd/bzip2 development packages, plus CMake ≥ 3.19, Protocol Buffers 3.21.12, Boost 1.72 — a build-host requirement, not a runtime one. [S18]
- **Not confirmed:** the exact krb5, cyrus-sasl-lib, snappy, lz4 and zstd package versions present in RHEL 9/10 BaseOS and AppStream. No Red Hat package manifest or rebuild package index could be retrieved in a form that allowed a defensible version claim (the RHEL 10 package manifest returned HTTP 403 on direct fetch), so this is recorded as missing evidence rather than inferred.

## 3. Architecture coverage per candidate artifact family

The table records what each artifact's **own published material** says about x86_64 and aarch64. Absence of an architecture statement is not evidence of support; it is an **E**.

| Artifact family (anchor) | x86_64 | aarch64 | Basis and reading |
| --- | --- | --- | --- |
| Apache Hadoop 3.4.2 | **D** | **D** | The 3.4.2 release page publishes both a `tar.gz` and a separate "Download aarch64 tar.gz"; Hadoop 3.3.4 is documented as "the first release to support ARM architectures". [S16, S20] |
| Hadoop native libraries (`libhadoop.so`) | **D** | **E** | The Native Libraries Guide describes the distribution as carrying a pre-built library in `lib/native` and documents building the library from source for a chosen platform. It documents x86-oriented example output only; the actual per-architecture contents of the 3.4.2 aarch64 tarball were **not inspected**. [S17, S18] |
| Apache ZooKeeper (3.9 line) | **D** (pure-Java bin tarball) | **E** | The project publishes `apache-zookeeper-[version]-bin.tar.gz`, i.e. an architecture-neutral Java distribution; no upstream architecture matrix was observed in this pass. [S38] |
| Apache Hive 4.0.1 / HMS | **D** | **E** | Hive's own compatibility table pins Hive 4.0.1 to **Java 8** (4.1.x → Java 17, 4.2.x → Java 21); installation prerequisites are Java 8, Maven 3.6.3, Protobuf 2.5, Hadoop 3.3.6. Pure-Java distribution; no architecture statement observed. [S21] |
| Apache Spark 3.5.6 | **D** | **D** | "Spark runs on both Windows and UNIX-like systems … and it should run on any platform that runs a supported version of Java. This should include JVMs on x86_64 and ARM64." Runtime set is "Java 8/11/17, Scala 2.12/2.13, Python 3.8+". [S22] |
| Trino 484 | **D** | **E** | Requirements are "64-bit required" Linux plus "a 64-bit version of Java 25, with a minimum required version of 25.0.1", recommending Eclipse Temurin; no architecture statement appears in the deployment requirements. Trino's own container build script defaults to `amd64,arm64`, which is evidence that arm64 builds exist upstream but is not a server support promise. [S23, S24] |
| Apache Airflow 3.4.0 | **D** | **E** | Prerequisites test Python 3.11–3.14, PostgreSQL 14–18, MySQL 8.0/8.4, SQLite and Kubernetes versions, and say only that Airflow "can be run on POSIX-compliant Operating Systems" with regular testing on "fairly modern Linux distributions". The upstream README carries separate AMD and ARM test badges; that is CI activity, not a documented supported-architecture statement. [S26, S25b] |
| Apache Ranger 2.9.0 | **D** | **E** | Release notes state the release is compatible with "Java: JDK 8", "Python3: 3.10+ (Ranger server and tools)", and reference databases PostgreSQL 13.16 / MariaDB 10.7.3; the build prerequisites say "JDK 1.8+". No architecture statement observed. [S28, S29] |
| FreeIPA / IdM | **D** | **E** | Delivered as operating-system packages rather than an upstream tarball. No explicit architecture matrix for the IdM server was observed; per-architecture RPM availability is therefore inferred from the distribution, not from IdM documentation. **L:** RHEL 10.0 documents that "The IdM server functions only partially or not at all. Specifically, you cannot install the `ipa-server-dns` package, and the embedded DNS server cannot be configured using the `-setup-dns` option", pending `bind-dyndb-ldap` fixes. [S4, S37] |
| PostgreSQL | **D** | **D** | Available as an OS Application Stream on both majors (16/18) and, independently, from the PostgreSQL YUM repository, which announces RHEL/AlmaLinux 10 RPMs "for PostgreSQL 17, 16, 15, 14 and 13 … for the x86_64, aarch64 and ppc64le architectures". [S3, S30] |
| MySQL 8.4 | **D** | **D** | MySQL's own yum repositories contain aarch64 RPM trees for EL9 and EL10 (`mysql-community-*` for `el/10/aarch64`, incl. server/client/libs packages), and Oracle Linux publishes a `mysql-community-server-8.4.13-1.el9.aarch64.rpm`. Note this is the vendor repository, not the OS Application Stream, which is x86_64-and-aarch64 per Red Hat's own stream pages. [S31, S32, S3] |
| Prometheus / Alertmanager | **E** | **E** | Releases are published as per-OS/per-architecture tarballs (the asset list shows darwin-amd64, darwin-arm64, freebsd-amd64, freebsd-arm64, aix-ppc64 and other combinations); a `linux-arm64` asset was not directly observed in the retrieved slice, so aarch64 coverage is recorded as unverified rather than assumed. [S36] |
| Grafana | **D** | **D** | The download page publishes a Red Hat/SUSE-package `grafana_<ver>_linux_arm64.rpm` (and `.deb`/tarball) next to the amd64 builds; the release asset list confirms arm64 rpm/deb artefacts. [S33, S34] |
| Grafana Loki | **E** | **E** | Not observed in this pass. Recorded as unverified. |
| Grafana Alloy | **D** | **D** | Release assets include `alloy-<ver>-1.arm64.rpm` and `alloy-<ver>-1.arm64.deb` alongside amd64, ppc64le and s390x packages. [S35] |

Two cross-cutting readings. First, aarch64 coverage is **strongest where the project publishes architecture-specific binaries** (Hadoop, Grafana, Alloy, MySQL, PostgreSQL) and **weakest where the artifact is pure Java or pure Python** (ZooKeeper, Hive/HMS, Ranger, Airflow, Trino server) — in those cases the artifact is architecture-neutral by construction but upstream makes no support statement, which is exactly the E condition. Second, JVM version, not CPU architecture, is the binding constraint for most of the Java family (see §5).

## 4. Packaging and disconnected-closure consequences

**D:** only part of the stack is an OS package. PostgreSQL, MySQL, FreeIPA, Grafana and Alloy are available as RPMs (OS stream or vendor repository); Hadoop, Hive/HMS, Spark, Trino, Ranger and Airflow are upstream distributions (tarball, Maven/assembly or Python package) with no supported enterprise-Linux RPM. [S3, S16, S21, S22, S23, S28, S30, S31, S33, S35] Prometheus and Alertmanager are published as tarballs only in the material observed here. [S36]

**Repository and stream structure (D, with inference marked).**

1. RHEL 9 keeps modularity; database streams such as `postgresql:16` and `mysql:8.4` are modules whose metadata and packages must both be mirrored for an offline closure. [S3, S13]
2. RHEL 10 has no modular content; a stream is a plain RPM set installed by name, which simplifies mirroring but removes parallel-version selection inside a stream. [S5]
3. Both majors distinguish BaseOS, AppStream and a CodeReady Linux Builder repository whose packages Red Hat marks unsupported. [S4] *Inference:* anything the platform builds must not depend on CRB packages at runtime, or the delivery closure silently includes unsupported content.
4. Third-party repositories carry their own GPG keys and their own stream lifetimes (PostgreSQL YUM, MySQL YUM, Grafana). [S30, S31, S33] *Inference:* each becomes an independently verified, independently expiring input to the disconnected mirror, not part of the OS release.
5. The x86-64-v3 baseline means platform-built binaries for RHEL 10 are not portable to v2-only hardware, and AlmaLinux explicitly warns that third-party packages for RHEL 10 target v3. [S12]

**JDK delivery is the single largest packaging consequence.** Under the candidate anchors, the Java services split into two incompatible JVM requirements: Trino 484 needs **Java 25** (25.0.1 minimum), while Hive 4.0.1/HMS and Ranger 2.9.0 document **JDK 8**, Hadoop 3.3+ supports **Java 8 and 11 (runtime only, compile with 8)**, and Spark 3.5.6 documents **Java 8/11/17**. [S23, S21, S28, S19, S22] On RHEL 10 the only OS-provided JDKs are 21 and 25, and on RHEL 9 the JDK 8 stream retires in November 2026. [S3, S6] Therefore, on **either** major, a durable delivery closure cannot be assembled from OS packages alone: the platform must ship and patch at least one vendor JDK (the Trino documentation itself recommends Eclipse Temurin) and must pin it independently of OS errata. Nothing in the sources read here states that Red Hat supports third-party JDKs on RHEL; that is an unverified operational assumption, not a documented capability.

**Python follows the same pattern for Airflow.** Airflow 3.4.0 requires Python 3.11 or newer ("Support for Python 3.10 has been removed"); its prerequisites test 3.11–3.14. [S27, S26] RHEL 9's full-life Python is 3.9, so an Airflow host on RHEL 9 must use the 3.12 stream (retires Apr 2027) or the 3.14 stream (retires May 2029) — both shorter than the OS. RHEL 10's Python 3.12 is full-life and satisfies Airflow's floor. [S3]

**Observability packaging is favourable.** Grafana and Alloy publish native aarch64 RPMs usable directly in a disconnected mirror; Prometheus/Alertmanager require the platform to wrap tarballs into its own packages or unpacked bundles. [S33, S35, S36]

## 5. What the artifacts support, what the platform must add, and what does not close

**Supported by the artifacts themselves, per their own statements (D):**

- Hadoop 3.4.2 on x86_64 and aarch64, from upstream binary distributions, on Java 8 or 11. [S16, S19, S20]
- Spark 3.5.6 on "JVMs on x86_64 and ARM64", Java 8/11/17. [S22]
- Trino 484 on 64-bit Linux with Java 25.0.1+ (architecture unstated). [S23]
- Airflow 3.4.0 on Python 3.11–3.14 with PostgreSQL 14–18 or MySQL 8.0/8.4. [S26]
- PostgreSQL and MySQL 8.4 as native packages on x86_64 and aarch64. [S30, S31, S32]
- Grafana and Alloy as arm64 RPMs/DEBs, plus x86_64. [S33, S34, S35]

**Requires the platform to build or package additional material:**

1. A vendor JDK 8 (Hive/HMS, Ranger) and/or JDK 17 (Spark 3.5.6) for RHEL 10, and a JDK 8 replacement for RHEL 9 after November 2026, since neither major supplies them durably. [S3, S6, S21, S28]
2. A pinned JDK 25 for Trino if the release must outlive the OS stream's December 2030 retirement, or if Red Hat's build is not the tested one (Trino tests against Temurin). [S3, S23]
3. Python 3.12/3.14 as an explicit, separately lifecycled dependency for Airflow on RHEL 9. [S3, S27]
4. Wrapping Prometheus/Alertmanager tarballs, and any upstream tarball services, into platform-signed bundles with their own inventory and source records — the PRD already forbids a mandatory registry and requires dependency-complete offline closure. [S36, PRD `ODH-DIST-002`]
5. Any platform-built native or RPM artefact targeting RHEL 10 must be built to the x86-64-v3 baseline if the released OS is RHEL 10/Rocky 10/AlmaLinux 10 (v3 default). [S12, S9]

**Gaps that do not close within the candidate set (L or unresolvable by packaging):**

1. **No OS-packaged JDK 8/11/17 exists on RHEL 10 at all**, so an "OS RPM only" Java closure is impossible on that baseline — this is a Red Hat statement, not an inference. [S6, S3]
2. **RHEL 9's JDK 8 stream retires in November 2026**, i.e. at the research date, so the "RHEL 9 + RPM JDK 8" closure is expiring at the moment it would be adopted. [S3]
3. **RHEL 10 excludes x86-64-v2 and older CPUs.** AlmaLinux can ship a v2 variant, but it warns third-party packages for RHEL 10 target v3 and that v2 installs suit only the OS package set. A x86-64-v2 hardware estate therefore cannot be served by a RHEL 10-class baseline with platform-built extras. [S7, S9, S12]
4. **RHEL 10.0 FreeIPA is documented as functioning "only partially or not at all"** for the integrated-DNS configuration (`ipa-server-dns` not installable). This is a functional gap, not an architecture gap; its status after 10.0 was **not confirmed**. [S4]
5. **A candidate-set version conflict, not an OS defect:** Spark 3.5.6 documents Java 8/11/17 only, while RHEL 10 offers 21 and 25. Either a JDK 17 is shipped alongside, or the Spark line moves (Hadoop's own wiki notes 3.5 requires JDK 17 server-side and supports 17/21 clients). Resolving this is a version-map decision, not a packaging fix. [S22, S19]
6. **Unverified, so not claimed either way:** aarch64 support for ZooKeeper, Hive/HMS, Ranger, Airflow and the Trino server; the per-architecture contents of the Hadoop 3.4.2 aarch64 tarball; Loki arm64 assets; Prometheus/Alertmanager `linux-arm64` assets; the exact krb5/cyrus-sasl/snappy/lz4/zstd package versions on either major. [S38, S21, S28, S26, S23, S36]

## 6. Bounded follow-up validation

These are future checks, not results. Each would convert an **E** into **D** or **L** for the version map:

1. Resolve one candidate baseline (RHEL 9 vs RHEL 10 class) and enumerate, on a real host of each architecture, `dnf repoquery` results for `java-*-openjdk`, `python3.*`, `postgresql*`, `mysql*`, `krb5-libs`, `cyrus-sasl-lib`, `openssl`, `snappy`, `lz4`, `zstd` — closing §2's missing package evidence.
2. Unpack the Hadoop 3.4.2 x86_64 and aarch64 tarballs and compare `lib/native` contents and `hadoop checknative -a` output, to establish whether native compression/TDE paths are equivalent across architectures.
3. Run Trino 484, Spark 3.5.6 and Hive 4.0.1/HMS on aarch64 with the intended JDK, since none of the three publishes an aarch64 support statement.
4. Confirm whether the RHEL 10 IdM integrated-DNS limitation persists in the current minor release, and whether FreeIPA server packages are published for aarch64 in the chosen distribution.
5. Verify Prometheus/Alertmanager and Loki aarch64 artefacts at the pinned version before claiming observability parity.

## Sources

All sources were retrieved on the research date; rolling vendor pages reflect the state observed then.

- **S1:** [Red Hat Enterprise Linux Life Cycle](https://access.redhat.com/support/policy/updates/errata) — phase model, ten-year life cycle, statement that future dates are approximations.
- **S2:** [Red Hat Product Life Cycles — RHEL table](https://access.redhat.com/product-life-cycles?product=Red+Hat+Enterprise+Linux) — GA and end dates for RHEL 9 and 10.
- **S3:** [Red Hat Enterprise Linux Application Streams Life Cycle](https://access.redhat.com/support/policy/updates/rhel-app-streams-life-cycle) — per-stream release/retirement dates for OpenJDK, Python, PostgreSQL, MySQL, MariaDB on RHEL 9 and 10.
- **S4:** [RHEL 10.0 Release Notes](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/10/html/10.0_release_notes/index) — architectures and kernel 6.12.0, x86-64-v3, toolchain versions, shipped languages/databases, IdM limitation, no-modularity note, repositories.
- **S5:** [RHEL 10 Application Streams](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/10/whats_new-rhel_10_0_application_streams) — explicit statement that no modular content ships with RHEL 10.
- **S6:** [Red Hat KB 7129242 — OpenJDK8/11/17 support on RHEL10](https://access.redhat.com/kb/7129242) — only JDK 21 in the RHEL 10 OpenJDK Headless repository.
- **S7:** [Considerations in adopting RHEL 9](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html-single/considerations_in_adopting_rhel_9/index) — RHEL 9 architecture minimums (x86-64-v2, ARMv8.0-A) with kernel 5.14.
- **S8:** [RHEL 9.0 Release Notes — Overview](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/9.0_release_notes/overview) — OpenSSL provided as 3.0.1 in RHEL 9.0.
- **S9:** [Architectures for RHEL 10.3](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/10/whats_new-rhel_10_3_architectures) — kernel 6.12.0-264.7.1, x86-64-v3 / ARMv8.0-A minimums.
- **S10:** [Major changes in RHEL 10.1](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/10/whats_new-rhel_10_1_major_changes) — OpenSSL 3.5 and post-quantum algorithm support, RPMv6 signatures.
- **S11:** [RHBA-2026:97064 — systemd update for RHEL 10](https://access.redhat.com/errata/RHBA-2026:97064) — `systemd-257-33.el10` packages for x86_64, aarch64, ppc64le, s390x.
- **S12:** [AlmaLinux OS 10.0 Release Notes](https://wiki.almalinux.org/release-notes/10.0.html) — supported architectures incl. x86_64_v2 and aarch64, kernel 6.12.0-55.9.1, glibc 2.39, no i686 packages, and the x86-64-v3/v2 deviation rationale.
- **S13:** [AlmaLinux OS 9.9 Release Notes](https://wiki.almalinux.org/release-notes/9.9.html) — kernel 5.14.0-741.22.1.el9_9, systemd 252-79, glibc 2.34-290.
- **S14:** [AlmaLinux Release Notes index](https://wiki.almalinux.org/release-notes/) — AlmaLinux 10 active support to 2030-05-31, security support to 2035-05-31; 9 line dates.
- **S15:** [Rocky Linux — Releases](https://docs.rockylinux.org/10/releases/) — Rocky 9/10 release, active-support and EOL dates.
- **S16:** [Apache Hadoop 3.4.2 release page](https://hadoop.apache.org/release/3.4.2.html) — separate x86_64 and "aarch64 tar.gz" downloads; release date 2025-08-29.
- **S17:** [Apache Hadoop 3.4.2 Native Libraries Guide](https://hadoop.apache.org/docs/r3.4.2/hadoop-project-dist/hadoop-common/NativeLibraries.html) — pre-built library in `lib/native`, build-from-source instructions, tested distributions.
- **S18:** [Apache Hadoop BUILDING.txt (branch-3.4.2)](https://github.com/apache/hadoop/blob/branch-3.4.2/BUILDING.txt) — JDK 1.8 build requirement, native build prerequisites (CMake 3.19+, protobuf 3.21.12, Boost 1.72, zlib/cyrus-sasl/openssl devel).
- **S19:** [Hadoop Java Versions](https://cwiki.apache.org/confluence/spaces/HADOOP/pages/100827883/Hadoop+Java+Versions) — Hadoop 3.3+ supports Java 8 and 11 at runtime, compile with Java 8; Hadoop 3.5+ requires JDK 17 server-side, 17/21 clients.
- **S20:** [Apache Hadoop 3.3.4 overview](https://hadoop.apache.org/docs/r3.3.4/) — "first release to support ARM architectures"; lz4-java/snappy-java replacing native codecs; Java 11 runtime support completed.
- **S21:** [Apache Hive README](https://github.com/apache/hive/blob/master/README.md) — Hive 4.0.1 → Java 8, 4.1.x → Java 17, 4.2.x → Java 21; Hadoop 3.x requirement.
- **S21b:** [Apache Hive — Manual Installation](https://hive.apache.org/docs/latest/admin/manual-installation/) — Java 8, Maven 3.6.3, Protobuf 2.5, Hadoop 3.3.6 prerequisites (rolling guide).
- **S22:** [Spark 3.5.6 Overview](https://spark.apache.org/docs/3.5.6/) — "JVMs on x86_64 and ARM64"; Java 8/11/17, Scala 2.12/2.13, Python 3.8+.
- **S23:** [Trino 484 deployment requirements](https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/installation/deployment.md) — 64-bit Linux, Java 25 with minimum 25.0.1, Temurin recommended, no architecture statement.
- **S24:** [Trino `core/docker/build.sh`](https://github.com/trinodb/trino/blob/master/core/docker/build.sh) — default build architectures "amd64,arm64".
- **S25:** [Trino 484 command line interface](https://trino.io/docs/current/client/cli.html) — CLI is a self-executing JAR requiring Java 11+ (client-side only, not the server requirement).
- **S25b:** [apache/airflow repository README](https://github.com/apache/airflow) — separate AMD and ARM test status entries; not a supported-architecture statement.
- **S26:** [Airflow 3.4.0 Prerequisites](https://airflow.apache.org/docs/apache-airflow/stable/installation/prerequisites.html) — Python 3.11–3.14, PostgreSQL 14–18, MySQL 8.0/8.4, POSIX OS wording.
- **S27:** [Airflow 3.4.0 Release Notes](https://airflow.apache.org/docs/apache-airflow/stable/release_notes.html) — Python 3.10 support removed, `requires-python >= 3.11`.
- **S28:** [Apache Ranger 2.9.0 — Release Notes (cwiki)](https://cwiki.apache.org/confluence/spaces/RANGER/pages/440304239/Apache+Ranger+2.9.0+-+Release+Notes) — JDK 8, Python 3.10+, PostgreSQL 13.16 / MariaDB 10.7.3 reference versions.
- **S29:** [Apache Ranger 2.9.0 release notes (project site)](https://apache.github.io/ranger/release-notes/2.9.0/) — release date 2026-08-08, packaging and dependency changes.
- **S30:** [PostgreSQL YUM repository — RHEL/AlmaLinux 10 packages available](https://yum.postgresql.org/news/rhel-10-packages-are-available/) — PostgreSQL 13–17 RPMs for EL10 on x86_64, aarch64 and ppc64le.
- **S31:** [MySQL 8.4 community repository — EL10 aarch64 index](https://repo.mysql.com/yum/mysql-8.4-community/el/10/aarch64/) — `mysql-community-*` aarch64 RPMs for Enterprise Linux 10.
- **S32:** [Oracle Linux 9 (aarch64) MySQL 8.4 Community repository](https://yum.oracle.com/repo/OracleLinux/OL9/MySQL84/community/aarch64/) — includes `mysql-community-server-8.4.13-1.el9.aarch64.rpm`.
- **S33:** [Grafana download — Linux on ARM64](https://grafana.com/grafana/download?platform=arm) — `grafana_<ver>_linux_arm64.rpm` and `.deb`, and arm64 tarballs.
- **S34:** [grafana/grafana releases](https://github.com/grafana/grafana/releases) — release asset list confirming arm64 rpm/deb artefacts.
- **S35:** [grafana/alloy releases](https://github.com/grafana/alloy/releases) — `alloy-<ver>-1.arm64.rpm` / `.arm64.deb` alongside amd64, ppc64le, s390x.
- **S36:** [prometheus/prometheus releases](https://github.com/prometheus/prometheus/releases) — per-OS/per-architecture tarball assets; linux-arm64 not directly observed.
- **S37:** [Installing Identity Management — RHEL 10](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/10/html-single/installing_identity_management/index) — IdM server/replica/client installation paths (used for delivery model only).
- **S38:** [apache/zookeeper README](https://github.com/apache/zookeeper) — `apache-zookeeper-[version]-bin.tar.gz` packaging; no architecture matrix observed.

## Contradictions and disputed evidence

- **Hadoop's aarch64 story is newer than most secondary writing suggests.** The 3.4.2 release page publishes a dedicated aarch64 tarball and the 3.3.4 overview calls itself "the first release to support ARM architectures", while the Native Libraries Guide still describes the distribution's pre-built library generically and documents only GNU/Linux x86-style example output. Both are from the same project at the same versions; the discrepancy is between the release channel (per-architecture tarballs) and the guide (build-your-own framing). Recorded, not resolved: the aarch64 tarball's native content remains unverified. [S16, S17, S20]
- **Spark 3.5.6's documented Java set (8/11/17) is narrower than RHEL 10's available JDKs (21/25).** Neither source is wrong; they simply do not overlap, which is why item 5 in §5 is stated as a candidate-set conflict rather than an OS limitation. [S22, S3]
- **Trino: no architecture statement vs. arm64 container builds.** The deployment requirements say only "64-bit", while the project's container build script defaults to `amd64,arm64`. Treating the latter as server support would overstate the documentation; it is recorded as E. [S23, S24]
- **RHEL 10 Application Streams documentation has two voices.** The Application Streams page states RHEL 10 distributes no modular content, while the Kickstart "package selection commands" page still documents module-stream syntax and says "In Red Hat Enterprise Linux 10, modules are present only in the AppStream repository". The first statement is the one used here (it is the release-note statement about content), but the contradiction is recorded because it would affect offline mirroring instructions. [S5, S4]

## Unverified and missing evidence

- Exact krb5, cyrus-sasl-lib, snappy, lz4, zstd, and RHEL 10.0 OpenSSL package versions on either major; no package manifest or repository index could be retrieved in a citable form (RHEL 10 package manifest returned HTTP 403).
- Per-architecture contents of the Hadoop 3.4.2 aarch64 tarball and whether native compression/TDE behave identically to the x86_64 build.
- aarch64 support statements for ZooKeeper, Hive/HMS, Ranger, Airflow and the Trino server — none publishes one in the material read.
- Grafana Loki aarch64 assets; Prometheus/Alertmanager `linux-arm64` assets.
- FreeIPA server architecture matrix and the current status of the RHEL 10.0 integrated-DNS defect.
- Whether Red Hat supports running third-party JDKs (Temurin/Corretto) on RHEL 9/10 — relevant to the recommended JDK delivery path, but not documented in the sources read.
- EL 10 rebuild-specific packaging of the observability stack (Rocky/Alma repositories were not inspected for Grafana/Alloy/Prometheus).

## Next steps

1. Hand §3's E rows to the R1 version map as explicit experiment gates rather than as support claims.
2. On one candidate baseline, capture a real `dnf repoquery` inventory for the runtime and library list in §2 to replace the missing package evidence.
3. Decide, in issue #24, whether the release is allowed to ship vendor JDKs — that single answer determines whether RHEL 10-class baselines are viable at all for Hive/HMS, Ranger and Spark 3.5.6.
