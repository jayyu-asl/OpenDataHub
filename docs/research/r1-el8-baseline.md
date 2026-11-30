# EL8 baseline facts for the R1 host-service stack

**Research date:** 2026-11-30 (environment clock). **Context:** [Establish the EL8 baseline facts the R1 stack must survive](https://github.com/jayyu-asl/OpenDataHub/issues/39), prerequisite fact-gathering for [Choose the Batch Lakehouse & HA artifact, runtime, and OS baseline](https://github.com/jayyu-asl/OpenDataHub/issues/24); scope taken from `PRD.md` (`ODH-CAT-001`, `ODH-IMPL-004`, `ODH-DIST-002`, `ODH-SUP-001`). Companion to the EL9/EL10 study [S33], whose structure and candidate version anchors this report follows.

## Scope and evidence standard

This is a public-primary-source, documentation and package-metadata study, **not a tested deployment matrix**. No EL8 host was installed, no package resolved on a real system, no binary executed, and no RPM or wheel unpacked. Every version and date below is cited to the page, index or advisory where it was observed; vendor pages are rolling material, so a number quoted here is a snapshot taken at the research date, not a guarantee.

Three evidence labels are used. **D** means the vendor's or project's own documentation, lifecycle page, advisory or package metadata states the fact. **L** means an explicit documented limitation that bears on the candidate stack. **E** means a combination that is not established either way and would need an experiment; an **E** is never a claim of failure. Researcher inference is labelled as such and never presented as a source statement.

Three restrictions bound the reading. First, no OS baseline is chosen and no artifact is recommended; issue #24 and the R1 version map own that decision. Second, only the EL8 line is in scope — RHEL 8, Rocky Linux 8 and AlmaLinux 8 on x86_64. EL9 and EL10 are referenced only as the comparison baseline already documented in [S33], not re-surveyed here; Debian/Ubuntu, SUSE, container base images and Kubernetes node OSes are explicitly out of scope. Third, the candidate artifact set is the one named in the ticket, not a release BOM: Java 17/21/25 runtimes, Trino 484, Airflow 3.4, Hadoop 3.5 (with 3.4.2/3.4.3 evidence where the same defect applies), Grafana/Loki/Alloy, PostgreSQL and MySQL 8.4.

The EL9 companion study was read from branch `research/r1-os-architecture-envelope` [S33] because that file is not present in this worktree; its EL9/EL10 figures are reused verbatim only where this report cites them, and are attributed to [S33] rather than re-derived.

Two evidence-collection limits are disclosed. The RHEL 8.0 release notes could be read only through the search provider's capture of `docs.redhat.com` (a direct fetch of other `docs.redhat.com` pages returned HTTP 403), so that one source is marked accordingly. Package versions were read from Red Hat's public UBI 8 and UBI 9 CDN repository indexes, which expose real `el8`/`el9` RPM names; they are package metadata, not an installed-system `rpm -q` transcript.

## 1. Lifecycle and phase of the EL8 line

**D:** Red Hat's product-life-cycle data (machine-readable endpoint, regenerated 2026-11-30 06:30 UTC) reports RHEL 8 type **"Maintenance Support"**, general availability 2019-05-07, full support ended 2024-05-31, maintenance support 2024-06-01 → 2029-05-31, extended add-on 2029-06-01 → 2033-05-31, final minor release **8.10**. [S1]

**D:** the same page states that "ELCP also replaces the RHEL Extended Life Cycle Support (ELS) offering beginning with RHEL 8.10 on 6/1/2029" and that ELCP "provides an additional four years of extended support for the last minor release". [S2] The 2033-05-31 end date is therefore an add-on entitlement, not part of a standard subscription: the standard-subscription answer for "is RHEL 8 supported on date X" ends 2029-05-31.

**D (and the single most consequential lifecycle sentence for this ticket):** "No new Application Streams will be released during the Maintenance Support Phase and Extended Life Phase since Software Enhancements are not permitted during these phases." [S2] RHEL 8 entered maintenance support on 2024-06-01 [S1], so its Application Stream set is closed. No future Python 3.13/3.14, OpenJDK 25 or PostgreSQL 18 stream can appear in the EL8 line.

| Line | Phase at 2026-11-30 | Standard support ends | Extended phase | Source |
| --- | --- | --- | --- | --- |
| RHEL 8 (8.10 final) | Maintenance Support since 2024-06-01 | 2029-05-31 | 2029-06-01 → 2033-05-31 (ELCP add-on) | **D** [S1, S2] |
| Rocky Linux 8 (8.10) | Maintenance (active support ended 2024-05-31) | 2029-05-31 | not stated on the pages read | **D** [S5]; conflicting wording in [S4] |
| AlmaLinux 8 (8.10) | Maintenance (active support ended 2024-05-01) | 2029-03-01 per AlmaLinux's own page | not stated | **D** [S6]; conflicting external date recorded in §9 |

**D:** Rocky Linux's version guide lists Rocky Linux 8 as released 2021-05-01, "Active Support Ends May 31, 2024", "End of Life May 31, 2029", latest 8.10. [S5] **D:** AlmaLinux's release-notes index states "Version 8 will have active support until 01 May 2024, and security support until 01 Mar 2029." [S6]

**Interpretation (not a source statement):** the rebuild dates are not interchangeable with RHEL's. An R1 support promise written against "EL8" inherits the *shortest* of the three if the promise is meant to cover Rocky and AlmaLinux hosts, i.e. AlmaLinux's 2029-03-01 date as published.

**D:** Rocky 8.10 and AlmaLinux 8.10 are the final minor releases; AlmaLinux 8.10 ships kernel 4.18.0-553.el8_10 and Rocky 8.10 lists release kernel 4.18.0-553. [S7, S5]

## 2. Platform floors: kernel, glibc, systemd, OpenSSL, krb5, cyrus-sasl, CPU

All EL8 rows are **D** from Red Hat package metadata or advisories observed on the research date; EL9 rows are shown for the delta only.

| Floor | EL8 (observed package) | EL9 (comparison) | Consequence for R1 |
| --- | --- | --- | --- |
| Kernel | 4.18 (4.18.0-553 at 8.10) [S7] | 5.14 [S33] | **D**; older kernel API surface, cgroup and io_uring feature gaps |
| glibc | **2.28** — `glibc-2.28-251.el8_10.53.x86_64.rpm` (2026-11-06) [S8] | 2.34 [S33] | **D**; this is the floor every EL8-compatible native binary must be linked against |
| systemd | **239** — `systemd-239-82.el8_10.19` [S14] | 252 [S33] | **D**; unit-file and resource-control feature set is older |
| OpenSSL | **1.1.1k** — `openssl-libs-1.1.1k-19.el8_10` (2026-11-25) [S10] | 3.0.x (3.5 from 9.8) [S33] | **D**; no OpenSSL 3 provider/API surface on EL8 |
| krb5 | **1.18.2** — `krb5-libs-1.18.2-34.el8_10` (2026-05-13) [S9] | **1.21.1** — `krb5-libs-1.21.1-10.el9_9.2` [S12] | **D**; different GSSAPI/ccache behaviour generation |
| cyrus-sasl | **2.1.27** — `cyrus-sasl-lib-2.1.27-6.el8_5` [S11] | **2.1.27** — `cyrus-sasl-lib-2.1.27-22.el9` [S13] | **D**; same upstream version, different patch level |
| x86-64 CPU baseline | x86-64 (v1) still usable; v1/v2 "marked deprecated" [S15] | x86-64-v2 minimum [S16] | see below |

**D:** Red Hat's knowledge article states: "Red Hat will upgrade the instruction set architecture (ISA) baseline to the x86-64-v3 microarchitecture level in RHEL 10 and x86-64-v1 and x86-64-v2 x86-64 microarchitecture level of CPUs will be marked deprecated in RHEL 8 and RHEL 9 and unsupported in RHEL 10." [S15] RHEL 9's architecture chapter independently requires "AMD and Intel 64-bit architectures (x86-64-v2)". [S16]

**Interpretation:** EL8 is the only major in the R1 envelope whose supported hardware includes x86-64-v1 CPUs. That matters only if the release promises to run on such hardware; it does not, by itself, make EL8 the better target.

**D:** the RHEL 8.0 release notes describe the base libraries as "The glibc libraries based on version 2.28" and list OpenJDK 8 and 11 as the shipped JDKs [S18] (read through the search provider's page capture; direct `docs.redhat.com` fetches were refused with HTTP 403 in this pass).

**Interpretation, flagged:** systemd 239 on EL8 predates the cgroup-v2 unified hierarchy default that EL9 adopted, so per-service memory/CPU accounting and `MemoryMax`-style controls will behave differently on the two majors. This report did not retrieve a vendor page stating the EL8 cgroup default; the consequence is **E**, not **D**.

## 3. EL8 Application Streams and their retirement dates

All rows are **D** from Red Hat's Application Streams life cycle table. "Full Life" is Red Hat's own designation for a stream maintained for the remaining life of the major release, with no separate retirement date. [S3]

| Runtime | EL8 streams (retirement) | EL9 streams (retirement) [S3 / S33] |
| --- | --- | --- |
| OpenJDK | 8 (Nov 2026); 11 (retired Oct 2024); 17 (Dec 2027); 21 (Dec 2029) — **no 25** | 1.8.0 (Nov 2026); 11 (Oct 2024); 17 (Dec 2027); 21 (Dec 2029); 25 (Dec 2030, from 9.7) |
| Python 3 | 3.6 (Full Life); 3.8 (May 2023); 3.9 (Nov 2025); 3.11 (May 2026); **3.12 (Full Life)** | 3.9 (Full Life); 3.11 (May 2026); 3.12 (Apr 2027); 3.14 (May 2029) |
| PostgreSQL | 9.6 (Nov 2021); 10 (May 2024); **12 (Full Life)**; 13 (May 2026); 15 (May 2028); 16 (May 2029) | 13 (Full Life); 15 (Nov 2028); 16 (May 2029); 18 (Nov 2030) |
| MySQL | 8.0 (Apr 2026); **8.4 (Full Life)** | 8.0 (Apr 2026); 8.4 (Apr 2029) |
| MariaDB (context only) | 10.3 (Full Life); 10.5 (May 2026); 10.11 (May 2028) | 10.5 (Full Life); 10.11 (May 2028); 11.8 (Sep 2028) |

Three consequences, stated as interpretation over **D** rows:

1. **At the research date, EL8's OpenJDK 8 stream is expiring (Nov 2026) and its Python 3.11 stream has already retired (May 2026).** The only EL8 stream that satisfies Airflow 3.4's Python floor and is still maintained is **3.12**, which is Full Life on EL8. On EL9, Python 3.12 retires Apr 2027. For Airflow specifically, EL8's OS Python horizon is *longer* than EL9's.
2. **MySQL 8.4 and PostgreSQL 16 are also more favourable on EL8 than their EL9 counterparts as stream lifetimes**: MySQL 8.4 is Full Life on EL8 versus Apr 2029 on EL9; PostgreSQL 16 runs to May 2029 on both, and EL8 additionally has PostgreSQL 12 Full Life. The PRD boundary that "MySQL does not imply MariaDB" still applies, so the MariaDB streams are context only.
3. **OpenJDK is the one place EL8 is strictly behind.** There is no OpenJDK 25 stream in the EL8 table at all, and §1's "no new Application Streams" rule makes one impossible. Trino 484 requires Java 25.0.1+ [S21], so on EL8 that JDK must come from a vendor, not from the OS.

## 4. FreeIPA / IdM in the EL8 line

**D:** the current RHEL 8 IdM packages are `ipa-server-4.9.13-21.module+el8.10.0+25041+701625f4.3.x86_64`, with `ipa-client`, `ipa-server-common`, `ipa-server-dns`, `ipa-server-trust-ad` at the same version, and `ipa-healthcheck-0.12-6.module+el8.10.0+...`. [S31] The `module+el8.10.0` build tag in the NEVRA and Red Hat's own advisory wording — "An update for the `idm:DL1` module is now available for Red Hat Enterprise Linux 8" — establish both the module packaging and the stream name. [S31, S32]

**Interpretation:** IdM is delivered as an EL8 **module stream** (`idm:DL1`), so an offline mirror must carry module metadata plus stream packages, not just RPMs; the same is true of the database streams in §3. The EL9 line's IdM version and packaging were not re-verified in this pass and are **E** here; [S33] records only the RHEL 10.0 integrated-DNS defect, not an EL9 version.

**E:** no architecture-specific statement for the EL8 IdM server was observed beyond the rebuilds' general x86_64/aarch64 support [S4]; the per-architecture availability of `ipa-server-dns` on EL8 is therefore inferred from repository content, not from IdM documentation.

## 5. Can the candidate artifacts run on EL8?

| Artifact | Evidence and constraints | Reading |
| --- | --- | --- |
| Java 17 / 21 runtimes | **D:** EL8 App Streams `java-17-openjdk` (retires Dec 2027) and `java-21-openjdk` (retires Dec 2029) exist [S3]. **D:** Adoptium publishes `temurin-17-jdk-17.0.21.1.0.2-0.x86_64.rpm` and `temurin-21-jdk-21.0.13.1.0.2-0.x86_64.rpm` in its **`rhel/8`** package tree [S20]. **D:** Temurin's build table says Linux/x64 builds for 8/11/17 target "CentOS 6 … glibc 2.12" and 20+ target "CentOS 7 … glibc 2.17" [S19]. | Runs on EL8; no glibc obstacle. **E** only for the exact 2.17/2.28 floor of a specific 17.0.21 build (the RPM's declared `Requires:` was not opened). |
| Java 25 runtime (needed by Trino 484) | **D:** no `java-25` stream exists for EL8 [S3]. **D:** Adoptium publishes `temurin-25-jdk-25.0.1.0.0.8-0`, `25.0.2.0.0.10-*`, `25.0.5.1.0.2-0` and JRE/headless variants in its `rhel/8/x86_64` tree [S20]. **D:** Adoptium notes "We are now building JDK25 on Linux/glibc platforms with a GCC14 devkit" and that JDK 25 UBI container images became UBI10-only [S19b]. | Usable only as a **platform-supplied vendor JDK**, not an OS package. The el8 RPM tree is vendor evidence that the package installs there; the devkit/toolchain change is why the container-image lineage does *not* prove EL8 tarball compatibility — **E** for the tarball's glibc floor at 25.0.x. |
| Trino 484 | **D:** "Trino requires a 64-bit version of Java 25, with a minimum required version of 25.0.1"; 8, 11, 17, 21 and 24 do not work. Linux "64-bit required"; no architecture or glibc statement. [S21] | The JVM requirement is satisfiable on EL8 only via the vendor JDK above. The server itself is a JVM distribution with no documented EL8 statement: **E** for tested operation, not for feasibility. |
| Airflow 3.4 | **D:** tested Python 3.11–3.14, PostgreSQL 14–18, MySQL 8.0/8.4; "can be run on POSIX-compliant Operating Systems"; "The only distribution that is used in our CI tests and that is used in the Community managed DockerHub image is `Debian Bookworm`." [S22] **D:** EL8's only maintained, Airflow-eligible OS Python is 3.12 (Full Life); 3.11 retired May 2026 and 3.13/3.14 do not exist as EL8 streams [S3, S2]. | **E.** EL8 is POSIX-compliant and Python 3.12 suffices, but upstream names no EL8/RHEL test coverage, and Python 3.13/3.14 Airflow hosts would need a platform-built interpreter. Whether Airflow 3.4's dependency closure publishes wheels for glibc 2.28 was **not audited** (see §6, item 4). |
| Hadoop 3.5 | **D:** "Apache Hadoop 3.5 and above: server side requires JDK17, client side supports JDK17 and JDK21." [S26] **L:** "as the native libraries were built with GLIBC 2.34+, these do not work on RHEL8. For deployment on those systems, stick with the JVM ssl support" — HADOOP-19719, present in the 3.5.0 release notes and in 3.4.3. [S23, S24] **D:** the distribution ships a pre-built `libhadoop.so` in `lib/native` and documents building it from source. [S25] | **L for the bundled Wildfly/OpenSSL native SSL path (`libwfssl`): it does not work on EL8.** The documented workaround is JVM SSL, i.e. losing native TLS. **E** for the glibc floor of the pre-built `libhadoop.so` itself (compression/CRC/ShortCircuitRead) — not inspected. JDK 17 is available on EL8 until Dec 2027 as an OS stream, after which it must be vendor-supplied. |
| Grafana | No EL8-specific requirement or floor was observed in this pass. **D:** the Grafana package channel for RHEL-family hosts is the `rpm.grafana.com` repository configured as "RHEL-Fedora" [S28]; [S33] records a RHEL/SUSE RPM plus arm64 assets and no OS-version matrix. | **E.** A RHEL-family RPM exists; an EL8 support statement was not found, so this study claims neither support nor failure. |
| Loki | No supported-platform page was observed in this pass. | **E.** Untouched by this report; distributed as Go binaries and container images. |
| Alloy | **D:** "Linux — Architectures: AMD64, ARM64 — Within the Linux distribution lifecycle." [S27] | Supported on EL8 **for as long as EL8 is within its lifecycle**, i.e. bounded by §1's dates, not by Alloy's own. |
| PostgreSQL | **D:** EL8 streams 12 (Full Life), 15 (May 2028), 16 (May 2029) [S3]. **D:** the PGDG repository states "PostgreSQL 18 will be the final major release supported on RHEL, Rocky Linux, and AlmaLinux 8", with the final update "on 14 November 2030 for PostgreSQL 18". [S29] | Runs on EL8 from either the OS stream or the vendor repository. Note the ceiling: PG 18 is the last PGDG major for EL8. |
| MySQL 8.4 | **D:** EL8 stream `mysql:8.4` is Full Life [S3]. **D:** Oracle publishes EL8 RPMs, e.g. `mysql-community-server-8.4.6-1.el8.x86_64.rpm` and `mysql84-community-release-el8-2.noarch.rpm`, in the 8.4 community repository [S30]. | Runs on EL8 as an OS stream or vendor RPM. |

**D (cross-cutting):** the RHEL rebuilds support x86_64 and aarch64 on the 8 line [S4]. This report's artifact analysis is x86_64-only, per the ticket.

## 6. One artifact build set or two?

The answer differs by artifact class, and the deciding mechanism is glibc symbol versioning, not the distribution name.

**D:** "You can't run a new program on an old glibc", and the standard remedy is to "build on the oldest platform you want to support", optionally with a newer toolchain against an older sysroot. [S17] A binary linked on an EL9 builder records `GLIBC_2.34` requirements (for example the `__libc_start_main`/`pthread_*` symbols that moved in 2.34) and the EL8 loader will refuse it before `main`. [S17]

Applying that rule to the candidate set:

1. **Pure-JVM and interpreted artifacts need one build set, not two.** Trino, Hadoop, Hive/HMS, Spark, Ranger, ZooKeeper and Airflow carry no glibc dependency of their own; their portability is decided by the JVM or interpreter underneath. Since the platform must ship a vendor JDK on EL8 anyway (§3, no OpenJDK 25 stream), the same vendor JDK line can serve both majors — Adoptium publishes a `rhel/8` RPM tree for 17/21/25 [S20], and its x64 builds target a CentOS 7-era glibc floor [S19]. The JDK 25 devkit change [S19b] makes that floor claim **E** for 25 specifically.
2. **Native artifacts need two build sets, or one built to the EL8 floor.** Anything the platform compiles into an `.so` or a native RPM on an EL9 builder is EL8-incompatible by construction [S17]. This is not hypothetical for the candidate set: Hadoop's own bundled native Wildfly/OpenSSL libraries are already built with "GLIBC 2.34+" and are documented as not working on RHEL 8 [S23, S24] — an upstream project has already taken the EL9-only path for a native component.
3. **The CPU baseline adds a second, independent axis.** A binary compiled for x86-64-v2 (the EL9 baseline [S16]) faults on v1-only hardware, and EL8 still permits v1 CPUs (deprecated, not unsupported) [S15]. So even an "EL8-floor glibc" build set does not automatically cover every EL8 host unless it is also compiled at the v1/v2 baseline the release intends to support.
4. **Python wheels are the same problem in a different notation.** *Inference, not verified:* pip's `manylinux_x_y` tags encode the same glibc floor, so Airflow's dependency closure is portable to EL8 only if every required artefact is published for `manylinux_2_28` or older. This audit was not performed; it is the most likely hidden blocker for Airflow on EL8 and is listed in §8.

**Therefore, as an interpretation of the evidence above:** one artifact build set can span EL8 and EL9 for the JVM/Python payloads provided the JDK and interpreter are shipped by the platform, but it cannot span both majors for prebuilt native components. Either the release builds all native material against the EL8 floor (glibc 2.28, and the x86-64 baseline it chooses), or it carries two native build sets. The Hadoop Wildfly native SSL case is the concrete instance where upstream has already chosen "EL9 only".

## 7. Deltas against the EL9 baseline that matter

| Delta | EL8 | EL9 | Why it matters to the decision |
| --- | --- | --- | --- |
| Remaining standard support | 2029-05-31 (then paid ELCP to 2033-05-31) [S1, S2] | 2032-05-31, ELS to 2036-05-31 [S1, S33] | An R1 released near the research date would spend most of its life on an EL8 line already past its standard-support end. This is the strongest argument against EL8 as the *primary* baseline. |
| Support phase | Maintenance since 2024-06-01; **no new Application Streams, ever** [S1, S2] | Full support until 2027-05-31 [S1] | EL8's runtime menu is frozen; EL9's is still growing (e.g. OpenJDK 25 arrived in 9.7). |
| glibc | 2.28 [S8] | 2.34 [S33] | Decides whether EL9-built native binaries and third-party prebuilt `.so`s run at all [S17]. |
| OpenSSL | 1.1.1k [S10] | 3.x (3.5 from 9.8) [S33] | Any component or Python/Perl binding that expects OpenSSL 3 APIs or providers has no EL8 story. Hadoop's move to OpenSSL-3-capable native code is exactly this pressure [S24]. |
| krb5 | 1.18.2 [S9] | 1.21.1 [S12] | Kerberos is in the R1 security boundary; credential-cache and GSSAPI behaviour must be certified per major, not assumed identical. **E.** |
| CPU baseline | v1 usable (deprecated) [S15] | v2 minimum [S16] | EL8 can serve older hardware; EL9 cannot. If the customer estate is pre-v2, that is an EL8-only capability, not a preference. |
| OpenJDK 25 | absent from the OS [S3] | available from 9.7, retires Dec 2030 [S3] | Trino 484 [S21] forces a platform-shipped JDK on EL8; on EL9 the OS could supply it until 2030. |
| Python 3.12 | Full Life [S3] | retires Apr 2027 [S3, S33] | Inverted: the Airflow-relevant OS Python lives *longer* on EL8 than on EL9. |
| MySQL 8.4 | Full Life [S3] | retires Apr 2029 [S3] | Same inversion, smaller effect. |
| IdM packaging | module stream `idm:DL1`, FreeIPA 4.9.13 [S31, S32] | module/version not re-verified here; **E** | Module metadata must be mirrored for EL8 offline closures. |
| Native artifact availability | documented upstream limitation already exists (Hadoop wildfly/OpenSSL) [S23, S24] | the same libraries work (glibc 2.34 is the build floor) | Evidence that the ecosystem's prebuilt native artefacts are drifting to EL9, which increases the maintenance cost of an EL8 lane over R1's life. |

## 8. Bounded follow-up validation

These are future checks, not results. Each would convert an **E** into **D** or **L**:

1. On a real EL8.10 host, run `java -version` for the Temurin 25.0.x el8 RPM and `readelf --version-info` / `objdump -T` on its `libjvm.so` to record the actual `GLIBC_*` floor [S17, S20].
2. Unpack the Hadoop 3.5.0 x86_64 tarball and run `hadoop checknative -a`, then compare the `lib/native` set and its glibc floors with the EL9 tarball — this separates the documented `libwfssl` limitation [S23] from the status of `libhadoop.so` [S25].
3. Install Airflow 3.4 into EL8's `python3.12` and audit the resolved wheel tags for any `manylinux_2_34`-or-newer artefact (§6, item 4).
4. Resolve the "one build set or two" question empirically: build the platform's native payload once against glibc 2.28 and once against 2.34, and run both on an EL8 host and a v1-only CPU host [S15, S17].
5. Confirm the EL8 IdM server package availability and version on Rocky 8.10 and AlmaLinux 8.10, and the AlmaLinux 8 security-support end date with the AlmaLinux project (§9).

## 9. Contradictions and disputed evidence

- **AlmaLinux 8 security-support end date.** AlmaLinux's own release-notes index says "security support until 01 Mar 2029" [S6], while third-party trackers surfaced during the search pass list 2029-05-31. AlmaLinux's own page is used here; the discrepancy is recorded, not resolved, because it changes an R1 support promise by three months.
- **Rocky Linux 8 support dates.** The 8-series release-notes page says "general support until 1 May 2024 and security support through 01 May 2029" [S4], while Rocky's own version guide table says "Active Support Ends May 31, 2024" and "End of Life May 31, 2029" [S5]. Both are Rocky material; the version guide is used here because it matches the RHEL-derived cadence, and the conflict is recorded.
- **Scope of the Hadoop RHEL 8 limitation.** The release note text is unambiguous ("the native libraries were built with GLIBC 2.34+, these do not work on RHEL8") [S23, S24], but it sits inside HADOOP-19719, "Upgrade to wildfly version with support for openssl 3", so the affected libraries are the Wildfly/OpenSSL native bindings, **not** necessarily every native library in the Hadoop distribution. This report deliberately does not generalise it to `libhadoop.so`.
- **`docs.redhat.com` reachability.** RHEL 8 release-note and "considerations" pages returned HTTP 403 on direct fetch in this pass, so the glibc-2.28 and shipped-JDK statements rest on a search-provider capture of the 8.0 release notes [S18] and on package metadata [S8]. The package metadata is the stronger evidence and agrees.

## 10. Missing evidence

- The declared `Requires:`/glibc floor of the Temurin 17/21/25 el8 RPMs, and whether Adoptium's `rhel/9` tree carries the same 25.0.x builds (the `rhel/8` tree was verified, the `rhel/9` tree was not).
- The glibc floor and per-architecture contents of Hadoop 3.5.0's prebuilt `libhadoop.so`.
- Whether any Airflow 3.4 dependency publishes only `manylinux_2_34`+ wheels.
- Any Grafana or Loki statement about EL8 support, minimum glibc, or a supported-OS matrix.
- EL9's FreeIPA version and module packaging at the research date (needed for a like-for-like IdM delta).
- The EL8 default cgroup hierarchy and its effect on systemd-239 resource controls.
- Whether Red Hat supports third-party JDKs (Temurin) on RHEL 8 at all — an operational assumption this report relies on but could not document.

## Sources

All sources retrieved 2026-11-30. Rolling vendor pages reflect the state observed then.

- **S1:** [Red Hat product-life-cycle data, RHEL versions 8/9/10](https://access.redhat.com/product-life-cycles/api/v1/products?name=Red%20Hat%20Enterprise%20Linux) — machine-readable phases, dates and final minor releases; regenerated 2026-11-30.
- **S2:** [Red Hat Enterprise Linux Life Cycle](https://access.redhat.com/support/policy/updates/errata) — ELCP replacing ELS from 2029-06-01; "No new Application Streams will be released during the Maintenance Support Phase".
- **S3:** [Red Hat Enterprise Linux Application Streams Life Cycle](https://access.redhat.com/support/policy/updates/rhel-app-streams-life-cycle) — per-stream release and retirement dates for OpenJDK, Python 3, PostgreSQL, MySQL, MariaDB on RHEL 8 and 9; Full Life designation.
- **S4:** [Rocky Linux 8 release notes](https://docs.rockylinux.org/8/release_notes/) — "general support until 1 May 2024 and security support through 01 May 2029"; x86_64 and aarch64; 8.10 as latest.
- **S5:** [Rocky Linux release and version guide](https://raw.githubusercontent.com/rocky-linux/wiki.rockylinux.org/main/docs/rocky/version.md) — Rocky 8 active support 2024-05-31, EOL 2029-05-31, 8.10 kernel and release date.
- **S6:** [AlmaLinux release notes index](https://almalinux.org/wiki/release-notes/) — "Version 8 will have active support until 01 May 2024, and security support until 01 Mar 2029."
- **S7:** [AlmaLinux 8.10 release notes](https://wiki.almalinux.org/release-notes/8.10.html) — distributed kernel 4.18.0-553.el8_10.
- **S8:** [UBI 8 BaseOS package index, `g/`](https://cdn-ubi.redhat.com/content/public/ubi/dist/ubi8/8/x86_64/baseos/os/Packages/g/) — `glibc-2.28-251.el8_10.53.x86_64.rpm`.
- **S9:** [UBI 8 BaseOS package index, `k/`](https://cdn-ubi.redhat.com/content/public/ubi/dist/ubi8/8/x86_64/baseos/os/Packages/k/) — `krb5-libs-1.18.2-34.el8_10`.
- **S10:** [UBI 8 BaseOS package index, `o/`](https://cdn-ubi.redhat.com/content/public/ubi/dist/ubi8/8/x86_64/baseos/os/Packages/o/) — `openssl-libs-1.1.1k-19.el8_10`.
- **S11:** [UBI 8 BaseOS package index, `c/`](https://cdn-ubi.redhat.com/content/public/ubi/dist/ubi8/8/x86_64/baseos/os/Packages/c/) — `cyrus-sasl-lib-2.1.27-6.el8_5`.
- **S12:** [UBI 9 BaseOS package index, `k/`](https://cdn-ubi.redhat.com/content/public/ubi/dist/ubi9/9/x86_64/baseos/os/Packages/k/) — `krb5-libs-1.21.1-10.el9_9.2`.
- **S13:** [UBI 9 BaseOS package index, `c/`](https://cdn-ubi.redhat.com/content/public/ubi/dist/ubi9/9/x86_64/baseos/os/Packages/c/) — `cyrus-sasl-lib-2.1.27-22.el9`.
- **S14:** [RHBA-2026:63120, systemd update for RHEL 8](https://access.redhat.com/errata/RHBA-2026:63120) — `systemd-239-82.el8_10.19` package set.
- **S15:** [Red Hat KB 7066628, x86-64 v1/v2 deprecation](https://access.redhat.com/kb/7066628) — "x86-64-v1 and x86-64-v2 … will be marked deprecated in RHEL 8 and RHEL 9 and unsupported in RHEL 10".
- **S16:** [Considerations in adopting RHEL 9 — architectures](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/considerations_in_adopting_rhel_9/ref_architectures_considerations-in-adopting-rhel-9) — "AMD and Intel 64-bit architectures (x86-64-v2)".
- **S17:** [How the GNU C Library handles backward compatibility (Red Hat Developer)](https://developers.redhat.com/blog/2019/08/01/how-the-gnu-c-library-handles-backward-compatibility) — "You can't run a new program on an old glibc"; build on the oldest platform to be supported.
- **S18:** [RHEL 8.0 release notes](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/8/html/8.0_release_notes/index) — "The glibc libraries based on version 2.28"; OpenJDK 8 and 11 shipped (read via search-provider capture; direct fetch returned HTTP 403).
- **S19:** [temurin-build FAQ](https://raw.githubusercontent.com/adoptium/temurin-build/master/FAQ.md) — Linux/x64 build environments: 8/11/17 → CentOS 6 / glibc 2.12; 20+ → CentOS 7 / glibc 2.17.
- **S19b:** [Eclipse Temurin 25 available](https://adoptium.net/news/2025/09/eclipse-temurin-25-available) — "building JDK25 on Linux/glibc platforms with a GCC14 devkit"; JDK 25 UBI images are UBI10-only.
- **S20:** [Adoptium RPM repository, `rhel/8/x86_64` package list](https://packages.adoptium.net/artifactory/api/storage/rpm/rhel/8/x86_64/Packages) — `temurin-17-jdk-17.0.21.1.0.2-0`, `temurin-21-jdk-21.0.13.1.0.2-0`, `temurin-25-jdk-25.0.1.0.0.8-0` … `25.0.5.1.0.2-0`.
- **S21:** [Trino 484 deployment requirements](https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/installation/deployment.md) — "a 64-bit version of Java 25, with a minimum required version of 25.0.1"; no architecture or glibc statement.
- **S22:** [Airflow 3.4 prerequisites](https://airflow.apache.org/docs/apache-airflow/stable/installation/prerequisites.html) — Python 3.11–3.14, PostgreSQL 14–18, MySQL 8.0/8.4; CI distribution is Debian Bookworm.
- **S23:** [Apache Hadoop 3.5.0 release notes](https://hadoop.apache.org/docs/r3.5.0/hadoop-project-dist/hadoop-common/release/3.5.0/RELEASENOTES.3.5.0.html) — HADOOP-19719: "as the native libraries were built with GLIBC 2.34+, these do not work on RHEL8 … stick with the JVM ssl support".
- **S24:** [HADOOP-19719 JIRA](https://issues.apache.org/jira/browse/HADOOP-19719) — "Upgrade to wildfly version with support for openssl 3"; same release-note text, Affects Version/s 3.5.0, 3.4.2.
- **S25:** [Hadoop 3.5.0 Native Libraries Guide](https://hadoop.apache.org/docs/r3.5.0/hadoop-project-dist/hadoop-common/NativeLibraries.html) — pre-built `libhadoop.so` in `lib/native`; build prerequisites zlib/openssl devel.
- **S26:** [Hadoop Java Versions](https://cwiki.apache.org/confluence/spaces/HADOOP/pages/100827883/Hadoop+Java+Versions) — "Apache Hadoop 3.5 and above: server side requires JDK17, client side supports JDK17 and JDK21."
- **S27:** [Grafana Alloy supported platforms](https://grafana.com/docs/alloy/latest/set-up/supported-platforms/) — "Linux — Architectures: AMD64, ARM64 — Within the Linux distribution lifecycle."
- **S28:** [Install Grafana Alloy on Linux](https://grafana.com/docs/alloy/latest/set-up/install/linux/) — Grafana package repository configured as "RHEL-Fedora" (`https://rpm.grafana.com`), i.e. the RHEL-family delivery channel for the Grafana stack.
- **S29:** [PostgreSQL YUM repository — EOL announcement for RHEL 8](https://yum.postgresql.org/news/news-rhel8-end-of-life/) — "PostgreSQL 18 will be the final major release supported on RHEL, Rocky Linux, and AlmaLinux 8"; final update 2030-11-14.
- **S30:** [MySQL 8.4 community repository, EL8 x86_64](https://repo.mysql.com/yum/mysql-8.4-community/el/8/x86_64/) — `mysql-community-server-8.4.6-1.el8.x86_64.rpm`, `mysql84-community-release-el8-2.noarch.rpm`.
- **S31:** [RHSA-2026:83460, `idm:DL1` update for RHEL 8](https://access.redhat.com/errata/RHSA-2026:83460) — `ipa-server-4.9.13-21.module+el8.10.0+25041+701625f4.3`, `ipa-server-dns`, `ipa-healthcheck-0.12-6`.
- **S32:** [RHSA-2025:17129](https://access.redhat.com/errata/RHSA-2025:17129) — "An update for the `idm:DL1` module is now available for Red Hat Enterprise Linux 8."
- **S33:** [Linux operating-system and CPU-architecture envelope for the R1 host-service stack](https://github.com/jayyu-asl/OpenDataHub/blob/research/r1-os-architecture-envelope/docs/research/r1-os-architecture-envelope.md) — the EL9/EL10 companion study used as the comparison baseline (branch `research/r1-os-architecture-envelope`).

Rejected/deprioritized: third-party EOL aggregators and vendor-comparison blogs (endoflife.date, endoflife.ai, computingforgeeks, stackurity) — useful for discovery of the RHEL 8 dates but superseded by Red Hat's own lifecycle endpoint [S1]; they are not cited as evidence and their AlmaLinux date disagrees with AlmaLinux's own page (§9). Oracle Linux errata entries mentioning krb5 1.18.2 were used only as corroboration, since [S9] is the Red Hat artefact itself. The StarRocks FAQ repeating the Hadoop RHEL 8 limitation was not cited because the upstream release note and JIRA state it directly.

## Next steps

1. Hand §5's **E** rows to the R1 version map as experiment gates, not support claims — Airflow on EL8 and the Grafana/Loki pair are the two that could still fail.
2. Decide, in issue #24, whether the release may ship vendor JDKs; that single answer determines whether Trino 484 can exist on EL8 at all, since EL8 has no OpenJDK 25 stream [S3, S21].
3. Decide whether any EL8 host class below x86-64-v2 must be supported; if not, the CPU-baseline advantage of EL8 disappears and the 2029 support horizon becomes the dominant argument [S1, S15, S16].
4. Treat the native build-set question (§6) as a packaging decision with a measurable test: one build against glibc 2.28 and one against 2.34, run on both majors.
