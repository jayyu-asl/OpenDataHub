# R1 foundation anchors: versions, support windows and license/redistribution facts

**Research date:** 2026-11-30 (environment clock). **Context:** [Establish current management, database and observability foundation anchors](https://github.com/jayyu-asl/OpenDataHub/issues/37), a prerequisite fact-gathering run for [Choose the Batch Lakehouse & HA artifact, runtime, and OS baseline](https://github.com/jayyu-asl/OpenDataHub/issues/24). Requirement seeds: `ODH-CAT-001`, `ODH-IMPL-002`, `ODH-IMPL-004`, `ODH-DIST-002`, `ODH-DIST-003`, `ODH-LIC-001`–`ODH-LIC-006`, `ODH-SUP-003` in [`PRD.md`](../../PRD.md).

## Scope and evidence standard

This is a public-primary-source, documentation/release-manifest study, **not a tested compatibility matrix**. No component was installed, no database upgraded, no scan or signature verification was executed, and no build was performed. **D** means a fact stated by an official upstream page, tagged release artifact, license file, or release API record observed on the research date; **L** means an explicit upstream limitation or deprecation; **E** means a combination or consequence still requiring an experiment or a human decision. D does not imply verified operation inside OpenDataHub.

Every version, date and license statement below cites the page it was observed on; nothing here is a recommendation, a version choice, legal advice, or a redistribution clearance. Rolling pages (documentation "latest", `endoflife.date`, GitHub release feeds) are identified as such, and the research date is recorded because most of them move. Two statements could not be confirmed and are marked **unconfirmed** rather than inferred. Secondary sources are used only where labelled and are never the sole basis for a decision-critical claim.

## 1. Observed anchors at 2026-11-30

| Item | Current stable observed | Upstream support window observed | License observed (primary text) |
| --- | --- | --- | --- |
| PostgreSQL | 19.0 (released 2026-11-19); 18.7, 17.12, 16.16, 15.20, 14.25 also published | 5 years per major; 19 → 2031-11-19; **14 unsupported since 2026-11-12** | PostgreSQL License (BSD/MIT-like) [S1, S4] |
| MySQL Server | 26.10.0 (2026-10-20); latest LTS lines 9.7 and 8.4 | LTS: 5 years premier + 3 years extended; Innovation: until next Innovation release | GPLv2, Community Edition [S6, S10] |
| MySQL Connector/J | 26.10.0 | "Single Release" model (latest only); supports MySQL 8.4 and higher, JRE 8+ | GPLv2 + Universal FOSS Exception v1.0 [S6, S11, S12] |
| Go | go1.27.4 | Two newest majors only (1.27, 1.26) | BSD-3-Clause [S14, S16] |
| Node.js (build-only) | v26.13.1 LTS (also 24 LTS, 22 maintenance) | v26 LTS 2026-10-28 → 2029-04-30; v24 → 2028-04-30; v22 → 2027-04-30 | MIT (plus embedded third-party texts) [S18, S19, S20] |
| Prometheus | 3.16.0 (published 2026-11-05) | 6-week minors; **LTS 3.13 → 2027-07-31**; 3.16 is not LTS | Apache-2.0 [S21, S22] |
| Alertmanager | 0.35.1 (published 2026-11-24) | No LTS/support-window statement found | Apache-2.0 [S23] |
| Grafana | 13.3.2 (published 2026-11-24) | 9 months per minor; 15 months for last minor of a major; 13.3.x → 2027-07-20; 12.4.x → 2027-05-24 | AGPL-3.0 (with Apache-2.0 subdirectories) [S24, S25, S27] |
| Loki | 3.7.11 (published 2026-11-27); 4.0.0-rc.6 pre-release exists | MAJOR ~yearly, MINOR ~quarterly; no numeric support window found | AGPL-3.0-only default, listed folders Apache-2.0 [S28, S29] |
| Alloy | 1.22.0 (published 2026-11-13) | Not stated | Apache-2.0 (default) [S31] |
| Syft | 1.57.2 (published 2026-11-16) | Not stated | Apache-2.0 [S33] |
| Trivy | 0.76.2 (published 2026-11-05) | Not stated | Apache-2.0; DB data artifact licensing unclear [S34, S35] |
| Cosign | 3.1.6 (published 2026-11-25) | Not stated | Apache-2.0 [S36] |

## 2. Item detail

### 2.1 PostgreSQL

- **Version and support window (D).** The support table lists 19.0 as the current minor for major 19, first release 2026-11-19, final release 2031-11-19; 18.7, 17.12, 16.16 and 15.20 are supported; **major 14 is listed `Supported: No` with final release 2026-11-12**, i.e. end-of-life 18 days before the research date. The policy is 5 years of support per major version after initial release, then a final minor release. [S1]
- **Upgrade and in-place migration constraints (D).** A major upgrade cannot be done in place on the data directory: dump/reload, `pg_upgrade`, or logical replication is required; minor upgrades are stop/replace-binaries/start, but the release notes must be read. [S1] The 19 release notes repeat that migration "from any previous release" needs `pg_dumpall`/restore, `pg_upgrade`, or logical replication, and list incompatibilities that specifically affect migration: `standard_conforming_strings` is forced `on`, so dumps taken with it `off` by pre-19 `pg_dump`/`pg_dumpall` will not load; `pg_upgrade` refuses clusters whose database/role/tablespace names contain CR/LF, and refuses `btree_gist` `inet`/`cidr` indexes; `MULE_INTERNAL` encoding is removed (dump/restore with a different encoding); JIT is now disabled by default; `max_locks_per_transaction` default moves 64 → 128. [S2]
- **Platform and architecture coverage (D).** "In general, PostgreSQL can be expected to work" on x86, PowerPC, S/390, SPARC, ARM, MIPS and RISC-V, 32/64-bit and both endiannesses where applicable, on current Linux, Windows, FreeBSD, OpenBSD, NetBSD, DragonFlyBSD, macOS, AIX, Solaris and illumos; official support is tied to build-farm verification, so a named architecture is not a per-OS certificate. [S3]
- **Artifact form (D).** The project offers ready-to-use packages/installers per OS family (Linux, macOS, Windows, BSD, Solaris) plus source archives, with the source in the main file browser and git.postgresql.org; the project does not itself publish one canonical vendor binary set. [S5] **Unconfirmed in this run:** which downstream party builds the specific Linux packages OpenDataHub would ship.
- **License (D).** The PostgreSQL License (BSD/MIT-like) permits use, copy, modification and distribution "for any purpose, without fee, and without a written agreement", conditioned on retaining the copyright notice and the two disclaimer paragraphs in all copies. No source-offer mechanism is required. [S4]

### 2.2 MySQL Server

- **Release model and version numbering (D).** Two tracks: LTS and Innovation. MySQL 9.7 was the last sequential-versioned line; calendar versioning `YY.M.P.U` applies from 26.10, with 26.7.0 (July 2026) the first calendar-versioned release. [S6] 26.10.0 was released 2026-10-20. [S8]
- **Support window (D).** An LTS series follows the Oracle Lifetime Support Policy: **5 years premier + 3 years extended support**. Innovation releases are "supported until the next Innovation release". [S6]
- **Which lines are LTS (D + E).** The supported-platforms matrix carries three columns — "Innovation", "9.7 LTS", "8.4 LTS" — and 26.10 does not appear as an LTS column. [S9] The 26.10 manual states that only 9.7.x LTS can upgrade directly into the first calendar-versioned lineage, that the lineage is "anchored by MySQL 9.7.0", and refers to a future "28.4.x LTS". [S6] **Researcher inference (E, not stated directly):** 26.10 is an Innovation release inside the 9.7-anchored lineage, and the currently supported LTS bases are 8.4 and 9.7. This inference conflicts with Oracle's own 26.10 FAQ text; see Contradictions.
- **Upgrade and in-place migration constraints (D).** Within an LTS series, functionality and data format do not change, so **in-place upgrades and downgrades are possible**. Upgrading to the next LTS series is supported (e.g. 8.4.x → 9.7.x); **skipping an LTS series is not supported**. Innovation releases can upgrade within their compatibility lineage (including to the LTS that closes it) but not across a lineage boundary; **Innovation downgrades require a logical dump and load**. Supported mechanisms named are in-place package replacement, logical dump/load (mysqldump, MySQL Shell dump utilities), the clone plugin, and replication-based topology upgrades. [S6]
- **Platform and architecture coverage (D).** The matrix covers Oracle Linux/RHEL/CentOS/Rocky 8, 9 and 10 on **x86_64 and arm64**; Ubuntu 22.04, 24.04 and 26.04 LTS on **x86_64 only**; SLES 15 SP6 and 16 on x86_64; Debian latest two majors; Windows Server 2016/2019/2022 on x86_64; macOS latest two majors on **arm64**. Platform EOL is explicitly independent of MySQL product EOL. [S9] **Inference (E):** an Ubuntu arm64 host is not in the published MySQL platform matrix even though the same architecture is supported on RHEL-family Linux.
- **License (D).** "MySQL Community Edition is freely available under GPLv2 licensing." Oracle also sells commercial editions; the manual's own text notes no official commitment that Community patches continue to ship simultaneously with commercial ones. [S10]

### 2.3 MySQL Connector/J (the JDBC driver the platform would ship)

- **Compatibility (D).** Connector/J 26.10 implements JDBC 4.2, **supports MySQL 8.4 and higher**, and supports **JRE 8 or higher** (JDK 8+ to compile). [S11] **Inference (E):** pairing Connector/J 26.10 with a MySQL 8.0 server would fall outside the driver's stated server floor, so any component still needing MySQL 8.0 forces a different driver line.
- **Lifecycle (D).** Connectors follow a single-release model — one current version that stays compatible with all supported server versions — rather than the server's LTS/Innovation split. [S6]
- **License (D).** "This software is released under version 2 of the GNU General Public License (GPLv2) … with the following additional permissions", and "this Connector is also subject to the Universal FOSS Exception, version 1.0". The licensing manual also contains a **"Written Offer for Source Code"** section. [S11, S13]
- **What the exception does and does not do (D).** The Universal FOSS Exception grants an additional permission to copy/use/distribute *Interfaces* between the Software and other OSI-approved or FSF-free software, so that linking the two — statically or dynamically — does not by itself require the other FOSS to adopt the Software's license; "nothing in this additional permission grants any right to distribute any portion of the Software on terms other than those of the Software License", and it grants nothing for use with software that is not "Other FOSS". [S12] It is not a general proprietary-linking permission.
- **Related history (D).** The older MySQL FOSS License Exception "no longer applies to new versions of the MySQL Client Libraries" as of MySQL Community 8.0.4 (2018-01-24) and has been replaced by the Universal FOSS Exception. [S12a]

### 2.4 Go

- **Version and window (D).** "Each major Go release is supported until there are two newer major releases." go1.27.0 was released 2026-08-19; go1.27.4 is the newest release (release history dated 2026-11-10, per-patch notes listing security fixes in cgo, `go` command, compiler, linker, `net/http`); go1.26.9 is the newest 1.26 patch. [S14] The current-version endpoint returns `go1.27.4` with an internal timestamp of `2026-11-02T20:36:20Z`; the release-history page dates the release 2026-11-10 — the two dates differ, so only "released November 2026" should be relied on. [S14, S14a] **Inference (E):** Go 1.25 left support when 1.27.0 shipped (Aug 2026), so the supported set is 1.27.x and 1.26.x.
- **Artifact form and verification (D).** Downloads are published as a source tarball plus per-OS/arch archives and installers (e.g. `linux-amd64`, `linux-arm64`, `linux-386`, `linux-armv6l`, `darwin-amd64/arm64`), each with a published SHA256 — for example `go1.27.4.linux-amd64.tar.gz` = `7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840`, `go1.27.4.src.tar.gz` = `73cfb8571aec0c01177687db87163d46aa20e9779672772891aa17654d9a6099`. Since Go 1.13 the `go` command downloads and authenticates modules through the Go module mirror and checksum database by default. [S15] **Inference (E):** a disconnected build must supply module content and a checksum-database policy explicitly; the default path assumes network access.
- **Runtime requirement (D).** Go 1.27 requires macOS 13 Ventura or later; on linux/ppc64 the toolchain now emits ELFv2 binaries requiring Linux kernel 3.13+; pure-Go programs still build as static, internally linked binaries by default, and `CGO_ENABLED=0` is needed to force a static binary when cgo options are present. [S17] No general Linux kernel/glibc minimum is stated in the material examined.
- **License (D).** BSD-3-Clause: source redistributions must retain the copyright notice, conditions and disclaimer; binary redistributions must reproduce them in documentation/materials; neither Google LLC nor contributor names may be used to endorse derived products. [S16] **Observation about the text, not a legal conclusion:** this license contains no express patent grant.

### 2.5 Node.js (build-only, for the UI)

- **Version and window (D).** v26.13.1 "Lithium" is LTS (first released 2026-05-05, last updated 2026-11-10); v24 "Krypton" and v22 "Jod" remain in support; v25 and v20 are EOL. v27 is Alpha (first release 2026-10-28). The published schedule gives v26 LTS 2026-10-28, maintenance 2027-10-20, end **2029-04-30**; v24 end 2028-04-30; v22 end 2027-04-30. [S18, S19]
- **Cycle change (D).** "Starting with Node.js 27, the release cycle will be annual and every major version will move to LTS status"; historically even-numbered majors became Active LTS and odd-numbered ones expired after six months. [S18]
- **License (D).** "Node.js is licensed for use as follows: Copyright Node.js contributors … Permission is hereby granted, free of charge …", i.e. an MIT grant, with the same LICENSE file embedding the licenses of bundled third-party components. [S20]
- **Distribution consequence (E).** Because the PRD serves fixed compiled UI assets from the controller and does not require production Node.js, Node is a build-time toolchain only; whether any Node-derived code is redistributed depends on whether built assets bundle Node-licensed code, which this study did not determine.

### 2.6 Prometheus

- **Version and LTS (D).** Latest release v3.16.0, release name "3.16.0 / 2026-11-04", published 2026-11-05. [S22] The LTS programme maintains **selected** releases for one year: 3.5 ended 2026-07-31; **Prometheus 3.13 (2026-07-01) is supported until 2027-07-31**; the next LTS is listed as TBD (2027-06 → 2028-07-31). LTS fixes are limited to issues with CVSS ≥ 7.0 plus toolchain updates, and exclude unstable/experimental features and OpenBSD support; support periods of two successive LTS releases must overlap by at least one month. Non-LTS minor releases "generally no longer receive bug fixes" after their 6-week cycle. [S21]
- **Artifact form (D).** Per-OS/arch archives on the release page, including `linux-amd64`, `linux-arm64` and non-Linux targets such as `aix-ppc64` and `darwin-*`; the release API record enumerates them. [S22]
- **License (D).** Apache License 2.0 at the v3.16.0 tag. [S22]
- **Runtime (D/E).** Single Go server binary with no documented interpreter/runtime prerequisite in the material examined; storage is local TSDB (E: retention/HA design is a separate certification question not studied here).

### 2.7 Alertmanager

- **Version (D).** v0.35.1, release name "0.35.1 / 2026-11-24", published 2026-11-24; per-OS/arch archives including `darwin-amd64`. [S23]
- **Support window (missing evidence).** The Prometheus LTS page lists only Prometheus releases; no Alertmanager LTS or dated support policy was found (see Missing evidence). **Inference (E):** Alertmanager's effective support window is whatever the next release cadence implies, which is not a documented commitment.
- **License (D).** Apache License 2.0 at the v0.35.1 tag. [S23]

### 2.8 Grafana

- **Version and support window (D).** v13.3.2 published 2026-11-24. [S24] The support policy is "each minor release is supported for 9 months after its release date" and "the last minor release of a major version receives extended support for 15 months"; the published table gives 13.3.x (released 2026-10-20) support end **2027-07-20**, 13.2.x **2027-05-18**, 13.1.x 2027-03-20, 13.0.x 2027-01-09, and 12.4.x (last minor of 12) **2027-05-24**. Releases: major yearly, minor every other month, patches at least monthly. [S25]
- **Artifact form (D, partial enumeration).** The v13.3.2 release publishes `grafana` (OSS) and `grafana-enterprise` `.deb`/`.rpm` packages for `linux_amd64`, `linux_arm64`, `linux_arm-6` and `linux_arm-7`, plus an SPDX JSON SBOM (`grafana-v13.3.2.spdx.json`). The asset list examined was partial, so this is not an exhaustive architecture list. [S24]
- **Runtime and platform requirements (D).** Supported operating systems: Debian/Ubuntu, RHEL/Fedora, SUSE/openSUSE, macOS, Windows — "installation … on other operating systems is possible, but is not recommended or supported". Supported browsers: Chrome/Chromium, Firefox, Safari, Edge, JavaScript required. Minimum 512 MB memory and 1 CPU core. [S26]
- **Database requirement (D, decision-relevant).** Grafana needs its own configuration database: SQLite 3, **MySQL 8.0+**, or **PostgreSQL 12+**; SQLite is not recommended for production; HA requires MySQL or PostgreSQL. "Grafana supports the versions of these databases that are officially supported by the project at the time a version of Grafana is released", and database migrations between backends are customer-managed and out of Grafana Support scope. [S26] **Inference (E):** the 8.0/12 floors are minima, not a statement that PostgreSQL 19 or MySQL 26.10 have been tested with 13.3.2.
- **License (D).** The `v13.3.2` `LICENSE` file is the full GNU AGPL v3 text. [S24] Grafana Labs' licensing page states the core projects (Grafana, Loki, Tempo) "have moved to AGPL" and points to GitHub for what remains Apache-licensed. [S27]

### 2.9 Loki

- **Version (D).** v3.7.11 published 2026-11-27. [S28] v4.0.0-rc.6 pre-releases were published 2026-11-27, so a major version is imminent; the docs state that the deprecated "Simple Scalable Deployment" mode "will be removed in Loki 4.0". [S28a, S29]
- **Cadence and support (D/partial).** MAJOR roughly yearly with possible compatibility breaks, MINOR roughly quarterly; upgrade documentation says cross-version jumps are riskier and recommends stepping versions. No dated per-version support window was found. [S29a]
- **License (D).** `LICENSING.md` at v3.7.11: "The default license for this project is AGPL-3.0-only"; the folders `clients/`, `pkg/framedstdcopy/`, `pkg/ingester/wal`, `pkg/logproto/`, `pkg/loghttp/`, `pkg/logqlmodel/`, `pkg/push`, `pkg/util`, `production/`, `tools/` are Apache-2.0, and `vendor/` keeps upstream licenses. The `LICENSE` file at the tag is the AGPL v3 text. [S28]
- **Storage constraint (L, decision-relevant).** Loki stores chunks and index in object storage; documented backends are GCS, S3, Azure Blob, IBM COS, Baidu BOS, Alibaba OSS, S3-API-compatible services (e.g. MinIO), plus the filesystem chunk store; Cassandra is deprecated. **HDFS is not among the documented backends.** [S29b] The filesystem object store page states: "Grafana Labs does not support the filesystem object store for production environments, including for customers who have purchased a support contract", and "running Loki as a cluster is not possible with the filesystem store" without a shared filesystem such as NFS, which "is likely to give you a poor experience". [S30] **Inference (E):** R1 lists HDFS as the only certified analytical backend and defers Ozone/S3-style object storage, so a Loki deployment either accepts a non-production-supported local filesystem path or requires an object-store dependency that R1 does not currently admit.

### 2.10 Alloy

- **Version (D).** v1.22.0 published 2026-11-13; assets include `alloy-1.22.0-1.amd64.deb` and other packaging. [S31]
- **Role and predecessor status (L).** Promtail reached **end of life on 2026-03-02**: "Commercial support has ended. No future support or updates will be provided." [S32] Alloy carries a `convert` command for Promtail configuration with best-effort semantics and documented warnings that metrics and logs differ after migration. [S32a]
- **License (D).** `LICENSE` at v1.22.0 is Apache 2.0. [S31] A repository `LICENSING.md` (observed on the default branch, not tag-pinned) states the default license is Apache-2.0 with one MIT-licensed file (`internal/component/loki/secretfilter/gitleaks.toml`). [S31a]

### 2.11 Syft

- **Version and artifact (D).** v1.57.2 published 2026-11-16; assets include `syft_1.57.2_checksums.txt`. [S33]
- **Capability relevant to `ODH-DIST-003` (D).** SPDX output is a first-class format: `-o spdx-json` / `spdx-tag-value`, alongside CycloneDX and Syft JSON, with multiple output flags permitted in one run. [S33a]
- **License (D).** Apache License 2.0 at the v1.57.2 tag. [S33]

### 2.12 Trivy

- **Version and artifact (D).** v0.76.2 published 2026-11-05; assets include `bom.json`. [S34]
- **Offline operation (D + L).** "Trivy requires internet connectivity in order to function normally." The vulnerability DB, Java DB and checks bundle are distributed as **OCI images in public registries** (`mirror.gcr.io`, `ghcr.io`); self-hosting those OCI databases in an internal registry is the documented path, the checks bundle is embedded in the binary as a fallback frozen at build time, VEX Hub is fetched over HTTPS from GitHub, Maven Central may be contacted for Java scanning (`--offline-scan` prevents it), and `check.trivy.dev` is used for update checks and telemetry (optional). [S34a]
- **License (D/L).** The Trivy source at v0.76.2 is Apache-2.0. [S34] The **vulnerability database content** is not clearly licensed: `trivy-db` (the builder) is Apache-2.0, but an upstream maintainer stated in a 2024 discussion that "some specific data sources used by trivy-db had unclear licenses, so although we could redistribute them, we couldn't relicense them into Apache2". [S35] That statement is two years old at the research date and is a maintainer comment, not a license file — treat as an unresolved redistribution question, not as either permission or prohibition.

### 2.13 Cosign

- **Version and artifact (D).** v3.1.6 published 2026-11-25; assets include per-artifact `.sigstore.json` bundles (e.g. `cosign-3.1.6-1.aarch64.rpm.sigstore.json`), `cosign_checksums.txt` and a detached `cosign_checksums.txt.sig`. [S36]
- **Disconnected verification (D).** Verification supports an on-disk public key (`cosign verify --key cosign.pub <image>`), local images from `cosign save`, and `cosign verify-blob <file> --bundle artifact.sigstore.json`; the docs state the newer protobuf bundle format "supports offline verification" and can be produced with `cosign bundle create`. A custom root (e.g. a private Sigstore deployment) can be supplied with `SIGSTORE_ROOT_FILE`. [S36a] **Inference (E):** key-based, bundle-carried verification is the documented shape that avoids public transparency-log dependency, but a fully offline key-ceremony and trust-distribution procedure is still an OpenDataHub design task.
- **License (D).** Apache License 2.0 at the v3.1.6 tag. [S36]

## 3. Redistribution posture (facts, not clearance)

**No item in this list is categorically redistribution-prohibited by its public license text.** The differences are in what obligations attach and whether the artifact is one the vendor is entitled to redistribute at all.

### 3.1 Permissive set — notices only

Apache-2.0 (Prometheus, Alertmanager, Syft, Trivy, Cosign, Alloy; plus the Apache-2.0 subdirectories of Grafana and Loki), MIT (Node.js, one Alloy file), BSD-3-Clause (Go) and the PostgreSQL License all permit redistribution of binaries and source without a source-offer mechanism. Observed obligations from the license texts: ship the license text, retain copyright/attribution and any `NOTICE` content, mark modified files, and (Apache-2.0 §3) accept the patent grant's termination if you sue over the work. [S4, S16, S20, S22, S23, S31, S33, S34, S36]

### 3.2 GPLv2 set — MySQL Server (Community) and Connector/J

GPLv2 §3 permits object-code distribution only with (a) the complete corresponding machine-readable source on a customary medium, (b) a **written offer valid for at least three years** to any third party, at no more than the cost of physically performing source distribution, or (c) the offer information you received (non-commercial only). [S10, S13] Consequences for a vendor distributing MySQL binaries: the corresponding source must be the exact build's source including modifications and build/install scripts, and a written offer must be honoured for its full term — **this is the classic "obligation-heavy but not blocked" case.** Connector/J adds the Universal FOSS Exception, which is scoped to interoperability interfaces with OSI-approved/FSF-free software and does not relax the GPLv2 distribution terms themselves. [S12]

### 3.3 AGPL-3.0 set — Grafana and Loki

AGPLv3 applies to these binaries as conveyed. Observed operative text in the Grafana `LICENSE`: §6 requires conveying the **Corresponding Source** whenever the object code is conveyed, by one of the enumerated means (physical medium with source; physical product with a written offer valid at least three years; a copy of the written offer, occasionally/non-commercially; equivalent access to the source from the same place at no further charge; or peer-to-peer with clear directions), and §13 adds that **if you modify the Program, your modified version must prominently offer all users interacting with it remotely over a network an opportunity to receive the Corresponding Source** from a network server at no charge. [S24] §6's "Installation Information" requirement applies only where the object code is conveyed in or with a "User Product"; whether an OpenDataHub bundle is such a product is a legal characterisation this study does not make. §5 treats an "aggregate" of independent works as not extending the license to the other parts — again a characterisation question, not a finding. [S24]

**Practical reading (researcher interpretation, not legal advice):** shipping unmodified Grafana/Loki binaries already triggers a corresponding-source delivery duty, so the disconnected-media workflow needs a source payload or a valid written offer for the exact pinned tags, including Grafana's Apache-2.0 and vendored subdirectories as they exist at that tag. Modifying either project (patches, configuration defaults baked into source, rebranding) additionally triggers §13's network offer for the modified version, which is the point where the obligation becomes operationally visible to customers interacting with the UI.

### 3.4 Unclear set — Trivy vulnerability/Java DB OCI artifacts

Apache-2.0 covers the Trivy program. The DB content is a separately distributed data artifact built from NVD, distribution and vendor advisory sources; upstream has described its relicensing status as unclear. [S35] An air-gapped design that mirrors those OCI images into OpenDataHub-controlled storage is a **redistribution act whose terms are not established by any file observed in this run.** Flag for qualified review; do not present mirroring as cleared.

### 3.5 What "source offer"/"corresponding source" would have to contain (documented mechanisms)

1. **GPLv2 (MySQL, Connector/J):** complete corresponding machine-readable source for the exact binaries distributed, or a written offer valid ≥3 years, or (non-commercial only) the upstream offer information; source must be the preferred form for modification, including build scripts, excluding only OS "major components" normally shipped with the OS. [S10, S13]
2. **AGPLv3 (Grafana, Loki):** Corresponding Source for the conveyed binaries by any §6 means, kept available "for as long as needed"; if modified, the §13 network offer to remote users; Installation Information only in the User Product case. [S24]
3. **Apache-2.0/MIT/BSD/PostgreSQL:** no source offer, but license text, `NOTICE`, attribution and modification marking must travel with the payload. [S4, S16, S20, S22, S31, S33, S34, S36]

What none of this establishes: whether OpenDataHub's own aggregate is a derivative work, whether a given customer delivery is a "User Product", whether trademark use is permitted, or whether any of these obligations are satisfied by the planned artifact-storage layout. Those are `ODH-LIC-002`–`ODH-LIC-006` decisions requiring qualified review.

## 4. Composition constraints these facts impose on R1 (E — inputs to decision #24, not choices)

1. **Grafana adds a second database dependency.** Grafana needs its own config DB (SQLite default, MySQL 8.0+/PostgreSQL 12+ for HA), and is separate from the management DB that `ODH-IMPL-004` describes. The PRD already says service databases are admitted separately; Grafana's is a concrete instance. [S26]
2. **Loki has no documented HDFS backend and its filesystem store is not production-supported.** With R1 admitting HDFS only, Loki's storage is an open dependency question (object store vs. unsupported local filesystem). [S29b, S30]
3. **The MySQL platform matrix is narrower than "any Linux".** arm64 exists only on the RHEL/OL family in the published matrix; Ubuntu is x86_64-only there. [S9]
4. **The Connector/J line and the MySQL server line are coupled.** Connector/J 26.10 supports MySQL 8.4+, JRE 8+; any 8.0 server need forces an older driver. [S11]
5. **Prometheus "latest" and Prometheus "LTS" are different support promises** (3.16.0 vs 3.13 to 2027-07-31, and LTS is CVSS ≥ 7.0-only). [S21]
6. **Go support moves every six months** — a pinned toolchain has a ~12-month security window, so the build toolchain needs its own update cadence independent of the shipped binaries. [S14]
7. **Node is a build-time dependency with a 2029-04-30 horizon for v26**, so the UI build toolchain must be re-pinned well inside a multi-year product support term. [S19]
8. **Supply-chain tooling needs an offline story per tool**: Trivy needs mirrored OCI DBs and a scanner-freshness policy; Cosign needs key/bundle distribution and a trust root; Syft is self-contained for SPDX JSON output. [S33a, S34a, S36a]
9. **PostgreSQL 19 migration is not in-place** and one of its listed incompatibilities (dumps with `standard_conforming_strings = off`) affects restores taken from older `pg_dump`. [S1, S2]
10. **Grafana's support clock is the shortest of the set** (13.3.x ends 2027-07-20), which constrains a long-lived R1 baseline more tightly than PostgreSQL (2031) or MySQL LTS windows. [S1, S25]

## 5. Contradictions

1. **MySQL 26.10's track and 8.0's status.** The 26.10 FAQ says "MySQL 26.10, 8.4, and 8.0 are actively supported for production use". [S10] The supported-platforms matrix has separate "Innovation", "9.7 LTS" and "8.4 LTS" columns, and the 26.10 manual speaks of a future "28.4.x LTS" that cannot be skipped from 8.4 — both consistent with 9.7 and 8.4 being the current LTS bases. [S6, S9] Separately, `endoflife.date` (secondary) records MySQL 8.0 premier support ended 2025-04-30 and extended support ended 2026-04-30, and lists 26.10 with premier/extended support marked "Yes" but no dates. [S37] These three cannot all be right; the research does not resolve which statement is authoritative.
2. **Go 1.27.4's release date.** The release-history page dates go1.27.4 to 2026-11-10; the `VERSION?m=text` endpoint carries `2026-11-02T20:36:20Z`. [S14, S14a] Only the month is treated as reliable here.
3. **PostgreSQL 18.7 date.** The versioning table gives 18.7 as current minor without a date; the PostgreSQL news post for that patch series is dated 2026-11-12 while `endoflife.date` records 18.7 at 2026-11-09. [S1, S37a] No date is asserted above for 18.7.
4. **Grafana "last minor gets extended support" vs. the enumerated table.** The policy sentence (15 months for the last minor of a major) and the table entry for 12.4.x (2026-02-24 → 2027-05-24, i.e. 15 months) agree; 13.x minors run 9 months. No contradiction found here, noted only because third-party trackers sometimes label 13.3 "LTS", which Grafana's own docs do not. [S25]

## 6. Missing evidence

- **Alertmanager support window** — no upstream LTS or dated support statement found; the Prometheus LTS page covers Prometheus only. [S21, S23]
- **Loki, Alloy, Syft, Trivy, Cosign per-version support commitments** — release cadence is documented for Loki, but no dated support/EOL policy was found for these four or for Alloy.
- **Grafana's actual tested database versions** — docs state minimums (MySQL 8.0+, PostgreSQL 12+) and defer to upstream support status; no statement that 13.3.2 is tested against PostgreSQL 19 or MySQL 26.10. [S26]
- **Trivy DB content licensing** — no license file or terms page observed for the DB data artifact; only a 2024 maintainer statement that some sources have unclear licenses. [S35]
- **Grafana Enterprise binary terms** — the free proprietary Enterprise binary is mentioned by Grafana Labs' relicensing material, but the license agreement and its redistribution restrictions were not retrieved in this run, so nothing is asserted about it. [S27]
- **Specific Linux distribution packages/binary provenance** for PostgreSQL and MySQL that OpenDataHub would actually ship (distribution vendor vs. upstream build) — not established. [S5, S9]
- **Go's general minimum host requirements** (kernel/glibc) — the 1.27 notes state only macOS 13+ and the linux/ppc64 ELFv2 kernel 3.13 requirement. [S17]
- **Artifact signature/verification status of Prometheus, Alertmanager, Grafana, Loki and Alloy releases** — the asset lists and pages examined do not state a signing scheme in a way verified here, whereas Cosign's own releases ship `.sigstore.json` bundles and a signed checksums file. [S22, S23, S24, S28, S31, S36]
- **No digest values are asserted anywhere in this document** except the two Go SHA256 checksums quoted verbatim from go.dev/dl. [S15]

## 7. Sources

All retrieved on the research date unless marked rolling.

- **S1:** [PostgreSQL versioning policy and supported-versions table](https://www.postgresql.org/support/versioning/) (rolling).
- **S2:** [PostgreSQL 19 release notes: migration to version 19 and incompatibilities](https://www.postgresql.org/docs/19/release-19.html).
- **S3:** [PostgreSQL 19 supported platforms](https://www.postgresql.org/docs/19/supported-platforms.html).
- **S4:** [PostgreSQL license](https://www.postgresql.org/about/licence/).
- **S5:** [PostgreSQL downloads](https://www.postgresql.org/download/).
- **S6:** [MySQL 26.10 reference manual §1.3 — Innovation and LTS, version numbering, compatibility lineages, upgrade/downgrade rules](https://dev.mysql.com/doc/refman/26.10/en/mysql-releases.html).
- **S7:** [MySQL 8.4 reference manual §1.3 — same release model, 4-part versioning from 8.4.13](https://dev.mysql.com/doc/refman/8.4/en/mysql-releases.html).
- **S8:** [Changes in MySQL 26.10.0 (2026-10-20)](https://dev.mysql.com/doc/relnotes/mysql/26.10/en/news-26-10-0.html).
- **S9:** [MySQL supported platforms matrix and platform lifecycle policy](https://www.mysql.com/support/supportedplatforms/database.html) (rolling).
- **S10:** [MySQL 26.10 FAQ A.1 — production status, LTS/Innovation definitions, Community GPLv2](https://docs.oracle.com/cd/E17952_01/mysql-26.10-en/faqs-general.html).
- **S11:** [Connector/J 26.10 compatibility with MySQL and Java versions](https://dev.mysql.com/doc/connector-j/en/connector-j-versions.html); [Connector/J 26.10 licensing information manual (GPLv2, Universal FOSS Exception, Written Offer for Source Code)](https://downloads.mysql.com/docs/licenses/connector-j-26.10-gpl-en.pdf).
- **S12:** [Universal FOSS Exception, version 1.0](https://oss.oracle.com/licenses/universal-foss-exception/).
- **S12a:** [MySQL FOSS License Exception — deprecated, replaced by the Universal FOSS Exception for client libraries from 8.0.4](https://www.mysql.com/about/legal/licensing/foss-exception/).
- **S13:** [mysql-connector-j LICENSE at the repository head (GPLv2 + Universal FOSS Exception)](https://github.com/mysql/mysql-connector-j/blob/HEAD/LICENSE) (rolling branch).
- **S14:** [Go release history and release policy](https://go.dev/doc/devel/release) (rolling).
- **S14a:** [Go current version endpoint](https://go.dev/VERSION?m=text).
- **S15:** [Go downloads with per-archive SHA256 checksums and module-mirror/checksum-database note](https://go.dev/dl/) (rolling).
- **S16:** [Go LICENSE at go1.27.4](https://raw.githubusercontent.com/golang/go/go1.27.4/LICENSE).
- **S17:** [Go 1.27 release notes — Ports: macOS 13 requirement, linux/ppc64 ELFv2, static-binary defaults](https://go.dev/doc/go1.27).
- **S18:** [Node.js releases and support status](https://nodejs.org/en/about/previous-releases) (rolling).
- **S19:** [Node.js release schedule JSON (v26 LTS/maintenance/end dates)](https://raw.githubusercontent.com/nodejs/Release/main/schedule.json) (rolling).
- **S20:** [Node.js LICENSE at v26.13.1](https://raw.githubusercontent.com/nodejs/node/v26.13.1/LICENSE).
- **S21:** [Prometheus long-term support policy and LTS list](https://prometheus.io/docs/introduction/release-cycle/) (rolling).
- **S22:** [Prometheus v3.16.0 release record and assets](https://github.com/prometheus/prometheus/releases/tag/v3.16.0); [LICENSE at v3.16.0](https://raw.githubusercontent.com/prometheus/prometheus/v3.16.0/LICENSE).
- **S23:** [Alertmanager v0.35.1 release record and assets](https://github.com/prometheus/alertmanager/releases/tag/v0.35.1); [LICENSE at v0.35.1](https://raw.githubusercontent.com/prometheus/alertmanager/v0.35.1/LICENSE).
- **S24:** [Grafana v13.3.2 release record, package assets and SPDX SBOM](https://github.com/grafana/grafana/releases/tag/v13.3.2); [LICENSE at v13.3.2 (AGPL-3.0, §6 and §13 text)](https://raw.githubusercontent.com/grafana/grafana/v13.3.2/LICENSE).
- **S25:** [Grafana self-managed version support policy and support-end table](https://grafana.com/docs/grafana/latest/upgrade-guide/when-to-upgrade/) (rolling `latest`).
- **S26:** [Install Grafana — supported operating systems, databases, browsers, sizing](https://grafana.com/docs/grafana/latest/setup-grafana/installation/) (rolling `latest`).
- **S27:** [Grafana Labs licensing page (core projects moved to AGPL)](https://grafana.com/licensing/); [relicensing announcement](https://grafana.com/blog/grafana-loki-tempo-relicensing-to-agplv3/).
- **S28:** [Loki v3.7.11 release record](https://github.com/grafana/loki/releases/tag/v3.7.11); [LICENSING.md at v3.7.11 (AGPL-3.0-only default, Apache-2.0 folders)](https://raw.githubusercontent.com/grafana/loki/v3.7.11/LICENSING.md); [LICENSE at v3.7.11](https://raw.githubusercontent.com/grafana/loki/v3.7.11/LICENSE).
- **S28a:** [Loki releases feed showing v4.0.0-rc.6 pre-releases dated 2026-11-27](https://github.com/grafana/loki/releases) (rolling).
- **S29:** [Loki overview — deployment modes and the SSD deprecation/removal in 4.0](https://grafana.com/docs/loki/latest/get-started/overview/) (rolling).
- **S29a:** [Loki release cadence](https://grafana.com/docs/loki/latest/release-notes/cadence/); [Upgrade Loki](https://grafana.com/docs/loki/latest/setup/upgrade/).
- **S29b:** [Loki storage configuration — documented object-store backends, filesystem chunk store, deprecated Cassandra](https://grafana.com/docs/loki/latest/configure/storage/).
- **S30:** [Loki filesystem object store — not supported for production; no clustering without a shared filesystem](https://grafana.com/docs/loki/latest/operations/storage/filesystem/).
- **S31:** [Alloy v1.22.0 release record and assets](https://github.com/grafana/alloy/releases/tag/v1.22.0); [LICENSE at v1.22.0](https://raw.githubusercontent.com/grafana/alloy/v1.22.0/LICENSE).
- **S31a:** [Alloy LICENSING.md (default Apache-2.0; one MIT file) — observed on the default branch](https://github.com/grafana/alloy/blob/main/LICENSING.md).
- **S32:** [Loki Promtail agent page — EOL 2026-03-02](https://grafana.com/docs/loki/latest/send-data/promtail/).
- **S32a:** [Migrate from Promtail to Alloy — `convert` command, best-effort conversion warnings](https://grafana.com/docs/alloy/latest/set-up/migrate/from-promtail/).
- **S33:** [Syft v1.57.2 release record and checksums asset](https://github.com/anchore/syft/releases/tag/v1.57.2); [LICENSE at v1.57.2](https://raw.githubusercontent.com/anchore/syft/v1.57.2/LICENSE).
- **S33a:** [Syft output formats — SPDX-JSON and CycloneDX](https://oss.anchore.com/docs/guides/sbom/formats/).
- **S34:** [Trivy v0.76.2 release record](https://github.com/aquasecurity/trivy/releases/tag/v0.76.2); [LICENSE at v0.76.2](https://raw.githubusercontent.com/aquasecurity/trivy/v0.76.2/LICENSE).
- **S34a:** [Trivy connectivity and air-gap requirements — OCI DBs, self-hosting, embedded checks, VEX Hub, Maven Central, telemetry](https://trivy.dev/latest/docs/advanced/air-gap/).
- **S35:** [trivy-db LICENSE (Apache-2.0)](https://github.com/aquasecurity/trivy-db/blob/main/LICENSE); [upstream maintainer statement that some DB data sources have unclear licenses](https://github.com/aquasecurity/trivy/discussions/8187) (2024, discussion, not a license file).
- **S36:** [Cosign v3.1.6 release record with `.sigstore.json` bundles and signed checksums](https://github.com/sigstore/cosign/releases/tag/v3.1.6); [LICENSE at v3.1.6](https://raw.githubusercontent.com/sigstore/cosign/v3.1.6/LICENSE).
- **S36a:** [Cosign verifying signatures — key-based and bundle-based verification, offline bundles, custom root](https://docs.sigstore.dev/cosign/verifying/verify/).
- **S37:** [endoflife.date MySQL — secondary tracker; used only to record the conflict](https://endoflife.date/mysql) (rolling, third-party).
- **S37a:** [PostgreSQL news post for the 2026-11-12 patch release set — secondary date cross-check](https://www.postgresql.org/about/news/postgresql-187-1712-1616-1520-1425-and-19-rc-2-released-3442/).

## 8. Next steps

1. Resolve the MySQL track question with Oracle-facing primary evidence (release notes for 9.7 and 26.7, or the release-model blog) before any MySQL line is proposed as an R1 LTS base; the current sources conflict. [S6, S9, S10, S37]
2. Retrieve Grafana's `LICENSING.md` and the Grafana Labs License Agreement at the pinned tag if the free Enterprise binary is ever a candidate; neither was verified here.
3. Obtain a written position on Trivy DB redistribution (or design around it by shipping only the program and requiring customer-supplied DB access) — this is the one supply-chain item whose terms are genuinely unresolved. [S35]
4. If Loki is in R1, decide the storage dependency explicitly: accepted non-production filesystem mode, or an object-store capability that R1 does not currently admit. [S29b, S30]
5. Confirm whether any R1 host profile is arm64 on Ubuntu: the MySQL platform matrix does not list it, which would make MySQL-on-Ubuntu-arm64 an uncertified combination. [S9]
