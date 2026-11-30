# Research: FreeIPA on RHEL 9 / Rocky Linux 9 / AlmaLinux 9 — EL9 facts for the R1 protected profile

**Research date:** 2026-11-30
**Context:** Evidence asset for OpenDataHub issue [#41](https://github.com/jayyu-asl/OpenDataHub/issues/41), which supplies the EL9 half of the two-major FreeIPA envelope needed by decision **#24** (protected-profile identity pin) in the Batch Lakehouse & HA version map (#23). Companion to `docs/research/r1-el8-baseline.md`, which establishes the EL8 side (ipa-server **4.9.13** delivered by the `idm:DL1` module).

**Provenance note:** the file `docs/research/r1-el8-baseline.md` was **not present** in this worktree when this research was done (`docs/research/` was empty), so its exact wording could not be re-read. The EL8 figures used below are the ones the ticket brief attributes to it (ipa-server 4.9.13 from `idm:DL1`); they were re-checked independently against EL8 packaging/life-cycle metadata where noted ([4], [14], [15]).

**Scope and evidence standard.** Public primary sources only: Red Hat product documentation, Red Hat errata and life-cycle pages, distribution build/repository metadata (AlmaLinux build tags, CentOS Stream and Rocky Linux package metadata), and upstream FreeIPA release notes. This is **documentation and package-metadata research**: no EL9 host was installed, no realm was created, no replica was promoted, no upgrade was exercised, and no performance, failover, FIPS or migration test was run. It is **not a tested matrix** and it does **not choose a FreeIPA version**. Where the ticket's framing and the retrieved evidence disagree (the "4.12-era" EL9 assumption), the evidence is reported and the disagreement recorded rather than smoothed over.

**Evidence markers used on every claim:**

- **D** — *documented*: stated in vendor/project documentation or errata text.
- **L** — *packaging metadata*: version, dependency or build facts read from repository/errata/build-system metadata (no narrative documentation).
- **E** — *researcher inference*: derived by this research from D/L facts; not stated by any source.

## Findings

1. **EL9 has no `idm` module stream at all; IdM is ordinary AppStream RPM content.**
   **Claim:** RHEL 9 "demodularized" the IdM installation packages, so an EL9 host installs `ipa-server` (and, for integrated DNS, `ipa-server-dns`) with plain `dnf install`; there is no stream to enable and therefore **no module stream lifetime to track** for EL9 IdM.
   **Sources:** [1] (Considerations in adopting RHEL 9, ch. 14: "IdM installation packages have been demodularized in RHEL 9"), [28] (Red Hat solution: "Module stream is missing in Red Hat Enterprise Linux 9 for Identity Management").
   **Support:** direct evidence (D). **Confidence:** high.

2. **Consequence: the EL9 IdM lifetime is the RHEL 9 life cycle, not a stream life cycle — while the EL8 side is a full-life module whose retirement is tied to RHEL 8.**
   **Claim:** Because EL9 IdM is non-modular, `ipa-server`/`ipa-client`/`ipa-server-dns`/`ipa-healthcheck` follow the RHEL 9 life cycle (full support to 2027-05-31, maintenance support to 2032-05-31, ELS add-on to 2034-05-31) with per-minor EUS streams layered on top. On the EL8 side, `Identity Management DL1` and `Identity Management Client` are listed as **Full Life Application Streams** of RHEL 8 (RHEL 8: maintenance support to 2029-05-31), and `389-ds 1.4` on RHEL 8 is a **Dependent Application Stream** — supported only as used by the stream that depends on it, not standalone.
   **Sources:** [1], [4] (Application Streams Life Cycle: RHEL 8 "Full Life Application Streams" table lists `Identity Management DL1` and `Identity Management Client`; "RHEL 8 Dependent Application Streams" table lists `389-ds 1.4`), [5] (RHEL life cycle dates).
   **Support:** direct evidence (D) for the stream classifications and dates; L for EL8 still being built as a module (see [14]: `imports/c8-stream-DL1/ipa-4.9.13-21.module+el8.10.0+91065+f06407c0.3`, 2026-10-16).
   **Confidence:** high for EL9; high for the EL8 classification, with the caveat recorded under *Contradictions*.

3. **The EL9 `ipa` package has already moved past 4.12: the current EL9 line is 4.13.x, and 4.13.4 is what 9.9 ships.**
   **Claim:** documented EL9 rebase history is 4.11 (RHEL 9.4) → 4.12.2 (9.5/9.6/9.7) → 4.13.x (9.8, 9.9). At the research date the newest EL9 build in AlmaLinux metadata is `ipa-4.13.4-1.el9_9` (2026-11-10), with `ipa-4.13.4-1.el9_8` in the 9.8 z-stream; the package changelog records "Rebase ipa to latest 4.13.x version for RHEL 9.8" (RHEL-120954) and "Rebase ipa to latest version for RHEL 9.9" (RHEL-178920).
   **Sources:** [9] (RHEL 9.4 release notes: "`ipa` rebased to version 4.11"), [10] (RHBA-2025:23390: RHEL 9.6 appstream `ipa` 4.12.2), [14] (AlmaLinux `ipa` tags), [21] (CentOS Stream 9 `python3-ipaserver-4.13.4` changelog), [24]–[26] (upstream 4.13.0/4.13.2/4.13.4 release notes exist and are shipped).
   **Support:** direct evidence (D/L mix); the *mapping of 4.13.4 to RHEL 9.9* is L (build tag `el9_9` + changelog `[rhel-9.9]` entries), not a Red Hat release-note sentence.
   **Confidence:** high that EL9 ≥ 9.8 carries 4.13.x; medium-high that 9.9's exact version is 4.13.4.

4. **`ipa-healthcheck` on EL9: 0.16 through the 9.4–9.7 line, 0.19 from 9.8.**
   **Claim:** RHEL 9.4 rebased `ipa-healthcheck` 0.12 → 0.16; the 0.16 branch is still what 9.7-era builds carry (`ipa-healthcheck-0.16-9.el9`, 2025-11-27), and EL9 9.8 repositories carry `ipa-healthcheck-0.19-1.el9`.
   **Sources:** [9] (0.12 → 0.16 at 9.4), [20] (AlmaLinux tags: `imports/c9/ipa-healthcheck-0.16-9.el9`, `imports/c9-beta/ipa-healthcheck-0.19-1.el9`), [30] (Rocky 9 AppStream listing `ipa-healthcheck-0.19-1.el9`), [31] (AlmaLinux 9.8 AppStream `ipa-healthcheck-0.19-1.el9`), [29] (RHBA-2026:18882, `ipa-healthcheck` update for RHEL 9).
   **Support:** direct evidence (D/L). **Confidence:** high for 0.19 in 9.8+; high for 0.16 at 9.4.

5. **`389-ds-base` on EL9 is also non-modular and has been rebased every recent minor: 2.7.0 (9.7) → 2.8.0 (9.8) → 2.9.0 (9.9), against 1.4.3.39 on EL8.**
   **Claim:** build tags show `389-ds-base-2.7.0-*.el9_7`, `2.8.0-*.el9_8` and `2.9.0-5.el9_9` (2026-11-10); EL8 carriers are `1.4.3.39-29.module+el8.10…`. The EL8 → EL9 directory-server major jump (1.4.x → 2.x) is therefore part of any two-major envelope, not a cosmetic rebase.
   **Sources:** [15] (AlmaLinux `389-ds-base` tags), [4] (EL8 `389-ds 1.4` classified as a *dependent* Application Stream).
   **Support:** direct evidence (L). **Confidence:** high for the version series; medium for "every minor" (the 9.5/9.6 series was not enumerated here).

6. **BIND on EL9 is a two-package world: a full-life BIND 9.16 stream plus a shorter-lived BIND 9.18 stream, each with its own `dyndb` plugin package.**
   **Claim:** RHEL 9's `BIND 9.16` is a *Full Life* Application Stream (supported for the RHEL 9 life cycle); `BIND 9.18` is a shorter stream (released Nov 2024, retirement May 2027, first in 9.5). EL9 `bind` builds are `9.16.50-*`. `bind-dyndb-ldap` on EL9 is `11.11`. A parallel `bind9.18-dyndb-ldap` package exists and *obsoletes* `bind-dyndb-ldap` (RHBA-2025:7346, "yum install bind, install bind9.18, as bind-dyndb-ldap obsoletes bind"), and the `ipa` changelog shows the split: 4.12.2-11 "Require bind9.18 32:9.18.29-2 and new bind-dyndb-ldap 11.11-1" for DNS-over-TLS, then 4.12.2-14 "Use new bind9.18-dyndb-ldap and bind9.18 **only** for DNS over TLS with the `ipa-server-encrypted-dns` package". RHEL 9.9 adds SELinux support for suffixed BIND packages "required for a smooth upgrade of the `freeipa-server-dns` package".
   **Sources:** [4], [11], [16], [17], [21], [8].
   **Support:** direct evidence (D for streams, D for errata/changelog text, L for versions). **Confidence:** high that both BIND variants exist on EL9 and that DoT pulls 9.18; medium on which variant a plain `ipa-server-dns` install resolves to on 9.9 (see *Unconfirmed*).

7. **`certmonger` and Kerberos: `certmonger` 0.79.20 shipped / 0.79.21 on the 9.8–9.9 branch; `krb5` 1.21.1 on EL9.**
   **Claim:** `certmonger` 0.79.20 is the current EL9 stable build (`0.79.20-1.el9`, 2025-12-04) with 0.79.21 in the `c9-beta` (9.8/9.9) branch; the 0.79.21 changelog states it "adds support to use the IPA API to request all certificates from PKI using the PKI python API rather than the REST or XML RPC" — i.e. the EL9 certificate-tracking path changes behaviour across this boundary. `krb5` builds on EL9 are `1.21.1-*` (latest seen `1.21.1-10.el9_9.2`, 2026-11-18); the KDC is the ordinary `krb5-server` package, not an Application Stream.
   **Sources:** [18], [19].
   **Support:** direct evidence (L, with the changelog text quoted from the packaging metadata). **Confidence:** high for krb5; medium for certmonger (branch tags, no per-minor Red Hat errata read).

8. **Integrated DNS on EL9 is documented as a working, installable feature — the RHEL 10.0 breakage has no EL9 counterpart in the documentation read here.**
   **Claim:** the RHEL 9 *Installing Identity Management* guide documents integrated-DNS installation end to end (interactive prompt "Do you want to configure integrated DNS (BIND)?", `--setup-dns`, `--forwarder`/`--no-forwarders`, `--auto-reverse`/`--no-reverse`, DNSSEC validation on by default with `--no-dnssec-validation` as the opt-out) and instructs `dnf install ipa-server ipa-server-dns`. RHEL 9.8 adds DNS-over-TLS for IdM DNS as a Technology Preview (including via `ansible-freeipa`). By contrast, RHEL 10.0 documents that "the IdM server functions only partially or not at all… you cannot install the `ipa-server-dns` package, and the embedded DNS server cannot be configured using the `-setup-dns` option… the integrated DNS feature remains unavailable" until `bind-dyndb-ldap` and related components are updated.
   **Sources:** [2] (RHEL 9 installing with integrated DNS), [13] (9.8 technology previews), [6] (RHEL 10.0 major changes).
   **Support:** direct evidence (D). **Confidence:** high.
   **Researcher inference (E):** the RHEL 10.0 failure mode is described in terms of `bind-dyndb-ldap` lagging BIND (9.18 in RHEL 10); RHEL 9 avoids it because the default IdM DNS path stays on the full-life BIND 9.16 + `bind-dyndb-ldap` 11.11 pairing, with 9.18 reachable only through the separate DoT package. This causal reading is inference, not a documented statement.

9. **The EL9 IdM server and all its tooling run on the system Python 3.9, not on an add-on runtime.**
   **Claim:** `python3` on RHEL 9 is Python 3.9, delivered as a non-modular BaseOS RPM and listed as a *Full Life* Application Stream; the unversioned `python` command points at 3.9. Package metadata confirms the IdM packages bind to it: `python3-ipaserver-4.13.4-1.el9` *Requires* `python(abi) = 3.9`, *Provides* `python3.9-ipaserver`/`python3.9dist(ipaserver)`, and installs into `/usr/lib/python3.9/site-packages`. Python 3.11 (9.2, retirement May 2026), 3.12 (9.4, Apr 2027) and 3.14 (9.8) exist as separate suites and are not what IdM imports.
   **Sources:** [22] (RHEL 9 Python chapter), [4], [21] (package Requires/file list), [23] (Python 3.9 upstream end-of-life, 2025-10-31).
   **Support:** direct evidence (D for the Python default; L for the RPM dependency and file layout). **Confidence:** high.
   **Researcher inference (E):** a protected profile pinned to EL9 will run IdM on an **upstream-EOL Python** whose maintenance is entirely Red Hat's; any "supported runtime" statement in the version map must say that, and must not assume Python 3.11/3.12 is used by IdM.

10. **Documented CPU-architecture coverage is the four RHEL 9 architectures.**
    **Claim:** RHEL 9.9 supports AMD/Intel 64-bit (x86-64-v2), 64-bit ARM (ARMv8.0-A), IBM Power LE (POWER9) and 64-bit IBM Z (z14/LinuxONE II or later). EL9 package metadata shows `ipa-server` and `ipa-server-trust-ad` built for all four (`ipa-server-4.13.4-4.eln160` in AppStream for aarch64/ppc64le/s390x/x86_64), and Red Hat's `bind9.18-dyndb-ldap` errata lists x86_64, aarch64, ppc64le and s390x as affected products.
    **Sources:** [7], [11], [32], [33].
    **Support:** direct evidence (D for the OS architecture list; L for the per-package arch matrix — the ELN/errata matrix is used as a proxy because per-architecture RHEL 9 AppStream file lists were not enumerated).
    **Confidence:** high for the OS list; medium for "IdM server on all four RHEL 9 arches" (see *Unconfirmed*).

11. **Cross-major IdM growth path is replica replacement, and in-place upgrade of EL8 IdM servers is explicitly unsupported.**
    **Claim:** to move a RHEL 8 IdM environment to RHEL 9 you must first add new RHEL 9 replicas to the RHEL 8 deployment, then retire the RHEL 8 servers. Red Hat states plainly: "Performing an in-place upgrade of RHEL 8 IdM servers and IdM server nodes to RHEL 9 is not supported", and recommends running `ipa-healthcheck` **before** migrating. Direct migration from RHEL 7 to RHEL 9 is also unsupported (incremental only).
    **Sources:** [3].
    **Support:** direct evidence (D). **Confidence:** high.

12. **Mixed-version coexistence is permitted only as a transient state, and the documentation warns of data corruption if it is prolonged.**
    **Claim:** "Migrate all servers in an IdM deployment as quickly as possible. Mixing different IdM versions in the same deployment for extended periods of time can lead to incompatibilities or possibly even unrecoverable data corruption." The documented procedure also requires ≥10 minutes between upgrading successive IdM servers so post-upgrade replication converges, and requires explicit transfer of the **CA renewal master** role, **CRL generation**, **DNA ID ranges**, and updating clients pinned to specific servers.
    **Sources:** [3].
    **Support:** direct evidence (D). **Confidence:** high.

13. **The documented EL8→EL9 procedure carries version-specific traps that a two-major envelope must state as prerequisites, not footnotes.**
    **Claim:** four documented traps: (a) target-version coupling — "If you are migrating to RHEL 9.0, do not update to a newer version than RHEL 8.6. Migrating from RHEL 8.7 is only supported for RHEL 9.1"; (b) FIPS — the RHEL 9 FIPS policy (140-3) blocks the AES HMAC-SHA1 KDF used by realms initialised on ≤ RHEL 8.6, so cross-version replicas fail in FIPS mode, and a mixed RHEL 8.10/RHEL 9.8 FIPS replica bug was fixed upstream in 4.13.2; (c) SID generation — after a replica reaches RHEL 9.2 the KDC may fail to issue TGTs to users without SIDs until `ipa config-mod --enable-sid --add-sids` is run; (d) HSM — a non-HSM CA/KRA installation cannot be turned into an HSM-based one by upgrade.
    **Sources:** [3], [25].
    **Support:** direct evidence (D). **Confidence:** high.

14. **There is no domain-level lever to encode compatibility: the documented topology reports min/max domain level 1 on both sides.**
    **Claim:** the migration guide's `ipa server-find --all` output shows `Min domain level: 1` / `Max domain level: 1` for the EL8 servers involved. Compatibility therefore has to be expressed as exact package/topology rules, not as an IPA domain-level gate.
    **Sources:** [3].
    **Support:** direct evidence (D) for the reported levels; the conclusion is **researcher inference (E)**. **Confidence:** medium (the domain-level output is illustrative sample output; max domain level 1 is well known but was not separately documented here).

15. **4.13 changes default behaviour in ways that matter when a 4.9 realm and a 4.13 realm must be described in one envelope.**
    **Claim:** upstream 4.13.0 enables **random serial numbers (RSNv3) and automatic removal of expired certificates** by default, **disables the compat tree and NIS configuration by default** on new deployments, ships a **Modern WebUI beta**, adds **LDAP system accounts (`sysaccount`)**, `ipa-idrange-fix`, `--force-server`, and DoT/DoH options; the EL9 9.8 build additionally notes "Pruning is enabled by default with RSN on RHEL 9.8". 4.13.4 is largely a **security-hardening** release that rewrites self-service ACIs and adds permission checks (CVE-2026-79678, CVE-2026-76578) via upgrade ACI scripts.
    **Sources:** [24], [25], [26], [21], [14].
    **Support:** direct evidence (D for upstream notes, L for the EL9 changelog lines). **Confidence:** high for the direction of these changes; medium for which of them are active in a given EL9 minor.

16. **Tool-based migration (`ipa-migrate`) is an alternative with a documented EL9 gap.**
    **Claim:** FreeIPA 4.12 introduced a specialised FreeIPA-to-FreeIPA migration tool, and EL9 builds carry `ipa-migrate`; RHEL 9.8's known issues record that "`ipa-migrate` does not migrate SSH public keys" (users' keys and ID overrides are not transferred).
    **Sources:** [27], [12], [21].
    **Support:** direct evidence (D). **Confidence:** high for the known issue; medium for how far Red Hat supports `ipa-migrate` as a *replacement* for replica replacement (the migration guide describes replica replacement only).

## Contradictions

1. **RHEL 8 `idm:DL1` life-cycle classification is stated two different ways by Red Hat.** The English Application Streams Life Cycle page lists `Identity Management DL1` under **RHEL 8 Full Life Application Streams** ([4]), while the zh_CN rendering of the same page carries an "Identity Management DL1 … retirement May 2024" row in its short-lived table. EL8 8.10 module builds were still being published in October 2026 (`ipa-4.9.13-21.module+el8.10.0+91065+f06407c0.3`, [14]) and `ipa-healthcheck-0.12-6.el8_10` in the same branch, which is inconsistent with a 2024 retirement. Not resolved; the envelope should cite the Full Life classification and the RHEL 8 end date (2029-05-31), and should not quote a 2024 date for DL1.
2. **Host in-place upgrade is supported while the same upgrade for IdM is not.** RHEL 9.9 release notes list supported Leapp paths "From RHEL 8.10 to RHEL 9.6, 9.8, and 9.9" ([8]), while the IdM migration guide says in-place upgrade of RHEL 8 IdM servers is not supported ([3]). Both are Red Hat statements about the same hosts. The reconciliation is **researcher inference (E)**: Leapp moves the OS, IdM must still be migrated replica-by-replica, and an envelope must not present Leapp as an IdM upgrade path. Related evidence that the two are not free of interaction: an EL9 `ipa` changelog entry resolves "IPU 9 -> 10: ipa-server breaks the in-place upgrade due to failed scriptlet" ([21]).
3. **The ticket's "4.12-era EL9" premise is stale.** The brief for this asset describes EL9 as "4.12-era"; EL9 9.8/9.9 carry 4.13.x ([14], [21], [24]–[26]). 4.12.2 is the 9.5–9.7 line. This is a premise-vs-evidence conflict, recorded rather than resolved: a pin that says "4.12" would select an older EL9 minor stream than the current one.

## Unconfirmed

- **RHEL 9.9's exact `ipa` version from Red Hat's own metadata.** 4.13.4 is inferred from AlmaLinux build tags (`el9_9`), CentOS Stream package metadata and changelog tags `[rhel-9.9]`; no Red Hat errata page naming 9.9 GA `ipa` was read.
- **Which BIND variant plain `ipa-server-dns` pulls on 9.9.** The changelog says `bind9.18`/`bind9.18-dyndb-ldap` is used "only for DNS over TLS with the `ipa-server-encrypted-dns` package", and 9.9 SELinux text mentions installing "multiple BIND packages … for a smooth upgrade of the `freeipa-server-dns` package"; the resolved dependency set per variant was not read.
- **Per-architecture RHEL 9 availability of `ipa-server-trust-ad`.** ELN metadata shows all four arches for 4.13.4; a Red Hat-side per-arch file list was not opened. Whether AD-trust (Samba-dependent) IdM roles are supported on s390x/ppc64le under RHEL 9 is **not** confirmed here.
- **`certmonger` 0.79.21 as the shipped 9.9 build.** Only branch (`c9-beta`) tags were seen; the last stable `c9` tag read is 0.79.20.
- **9.5/9.6 `389-ds-base` versions.** Only 9.7, 9.8 and 9.9 tags were enumerated.
- **The reverse direction of coexistence:** whether an EL8 4.9.x server may be added as a replica *into* a 4.13 realm. The documentation read covers only EL8 → EL9.
- **Whether EL9 documents any *partial* degradation of IdM DNS.** No such statement was found; absence of evidence here is not proof of absence, since only the install/DNS/DoT/known-issue pages listed in *Sources* were read.
- **Tested behaviour of anything above.** No install, realm, replica, upgrade, FIPS or failover was executed; all statements are documentation- or metadata-derived.

## What this most likely constrains for the protected-profile pin (no version selected)

- **Package-vs-module asymmetry must be explicit.** The envelope cannot be written as "idm:DL1 on EL8, idm:DL1 on EL9": EL9 has no stream ([1], [28]), so EL9 pins must name exact RPM NEVRAs and the RHEL 9 minor stream (and its EUS window), while EL8 pins name the module stream.
- **The EL9 side must be pinned by minor stream, not by IPA version alone.** 4.13.x is the current EL9 line and each recent minor rebased both `ipa` and `389-ds-base` ([14], [15]); "IPA 4.13" without a 9.8/9.9 (and EUS) anchor is not a reproducible pin.
- **Lifetimes are not symmetric.** EL8 IdM ends with RHEL 8 maintenance support (2029-05-31); EL9 IdM ends with RHEL 9 (2032-05-31) ([4], [5]). A "two-major envelope" therefore has a built-in ~3-year tail where only EL9 exists.
- **Upgrade is a migration project, not an upgrade step.** "In-place upgrade of EL8 IdM servers is not supported" plus the corruption warning against prolonged mixed versions ([3]) forces the envelope to declare a replica-replacement procedure, a per-server pause, CA-renewal-master/CRL/DNA handover, and a bounded mixed-version window.
- **Prerequisites that must be stated, not assumed:** FIPS history (realms initialised ≤ RHEL 8.6), SID generation after 9.2, HSM CA/KRA impossibility-by-upgrade, and the ≥10-minute inter-server pause ([3], [25]).
- **Runtime honesty:** EL9 IdM runs on Python 3.9 (`python(abi) = 3.9`), which is upstream-EOL since 2025-10-31 and vendor-maintained ([21], [22], [23]).
- **DNS dependency surface:** the protected profile's DNS choice must name the BIND variant and matching `dyndb` package (`bind` 9.16 + `bind-dyndb-ldap` 11.11 vs `bind9.18` + `bind9.18-dyndb-ldap`), because the two coexist on EL9 and one obsoletes the other ([11], [16], [17], [21]).
- **Architecture claims:** RHEL 9 offers four architectures ([7]); IdM packaging appears to cover all four, but AD-trust role coverage per architecture is unconfirmed — the envelope should not promise AD trust on every architecture until verified ([32], [33]).
- **EL9 is not a stepping stone to RHEL 10 integrated DNS.** RHEL 10.0 documents `ipa-server-dns` as uninstallable and `--setup-dns` as unavailable ([6]); any forward-looking statement in the map should treat RHEL 10 IdM DNS as blocked at 10.0, not as an easy continuation.

## Sources

Numbered references used above. Locale variants are noted where the page was retrieved in a localized rendering of the same English document.

1. Red Hat Enterprise Linux 9 — *Considerations in adopting RHEL 9*, ch. 14 "Identity Management" (IdM packages demodularized). https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/considerations_in_adopting_rhel_9/assembly_identity-management_considerations-in-adopting-rhel-9
2. Red Hat Enterprise Linux 9 — *Installing Identity Management*, ch. 2 "Installing an IdM server: With integrated DNS, with an integrated CA as the root CA". https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/installing_identity_management/installing-an-ipa-server-with-integrated-dns_installing-identity-management
3. Red Hat Enterprise Linux 9 — *Migrating to Identity Management on RHEL 9*, ch. 2 "Migrating your IdM environment from RHEL 8 servers to RHEL 9 servers". https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/migrating_to_identity_management_on_rhel_9/assembly_migrating-your-idm-environment-from-rhel-8-servers-to-rhel-9-servers_migrating-to-idm-on-rhel-9
4. Red Hat — *Red Hat Enterprise Linux Application Streams Life Cycle* (RHEL 8/9/10 stream tables, incl. RHEL 8 Full Life `Identity Management DL1`, RHEL 8 Dependent `389-ds 1.4`, RHEL 9 Full Life `BIND 9.16`/`Python 3.9`, RHEL 9 stream `BIND 9.18` Nov 2024–May 2027). https://access.redhat.com/support/policy/updates/rhel-app-streams-life-cycle
5. Red Hat — *Red Hat Enterprise Linux Life Cycle* (RHEL 8 to 2029-05-31; RHEL 9 full support to 2027-05-31, maintenance to 2032-05-31, ELS to 2034-05-31). https://access.redhat.com/support/policy/updates/errata
6. Red Hat Enterprise Linux 10 — *Major changes in RHEL 10.0*, § Identity Management (IdM server "only partially or not at all"; `ipa-server-dns` not installable; `-setup-dns` unavailable pending `bind-dyndb-ldap` updates). Retrieved via the German locale rendering of the English page: https://docs.redhat.com/de/documentation/red_hat_enterprise_linux/10/whats_new-rhel_10_0_major_changes
7. Red Hat Enterprise Linux 9.9 — *Release Notes*, ch. 2 "Architectures for Red Hat Enterprise Linux 9.9" (x86-64-v2, ARMv8.0-A, POWER9, IBM z14/LinuxONE II). Retrieved via the pt-BR locale rendering: https://docs.redhat.com/pt-br/documentation/Red_Hat_Enterprise_Linux/9/html/9.9_release_notes/architectures
8. Red Hat Enterprise Linux 9.9 — *Release Notes*, ch. 1 "Overview" (in-place upgrade from RHEL 8.10 to 9.6/9.8/9.9; IdM new features; SELinux policy for suffixed BIND packages). https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/9.9_release_notes/overview
9. Red Hat Enterprise Linux 9.4 — *Release Notes*, "Identity Management" (`ipa` rebased to 4.11; `ipa-healthcheck` 0.12 → 0.16). Retrieved via the zh-CN locale rendering: https://docs.redhat.com/zh-cn/documentation/red_hat_enterprise_linux/9/html/9.4_release_notes/new-features-identity-management
10. Red Hat — RHBA-2025:23390, "ipa bug fix and enhancement update" for RHEL 9.6 Extended Update Support (fixed packages `ipa 0:4.12.2-14.el9_6.8`). https://access.redhat.com/errata/RHBA-2025:23390
11. Red Hat — RHBA-2025:7346, "bind9.18-dyndb-ldap bug fix and enhancement update" for RHEL 9 (fix RHEL-80345: "yum install bind, install bind9.18, as bind-dyndb-ldap obsoletes bind"; affected products list x86_64, aarch64, ppc64le, s390x). https://access.redhat.com/errata/RHBA-2025:7346
12. Red Hat Enterprise Linux 9.8 — *Release Notes*, ch. 11 "Known issues" (`ipa-migrate` does not migrate SSH public keys). https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/9.8_release_notes/known-issues
13. Red Hat Enterprise Linux 9.8 — *Release Notes*, ch. 8 "Technology previews" (§8.3.7 IdM: encrypted DNS/DoT via `ansible-freeipa`; Modern Web UI technology preview). https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/9.8_release_notes/technology-previews
14. AlmaLinux OS Foundation — `ipa` package build tags (`imports/c9/ipa-4.13.4-1.el9_9`, `…-el9_8`, `imports/c9/ipa-4.12.2-22.el9_7.*`, `imports/c8-stream-DL1/ipa-4.9.13-21.module+el8.10.0+91065+f06407c0.3`). https://git.almalinux.org/rpms/ipa/tags
15. AlmaLinux OS Foundation — `389-ds-base` build tags (`2.9.0-5.el9_9`, `2.8.0-*.el9_8`, `2.7.0-*.el9_7`, `imports/c8-stream-1.4/389-ds-base-1.4.3.39-29.module+el8.10…`). https://git.almalinux.org/rpms/389-ds-base/tags
16. AlmaLinux OS Foundation — `bind` build tags (`9.16.50-12.el9_9.1`, `9.16.50-11.el9_9`; EL10 `9.18.33-*`). https://git.almalinux.org/rpms/bind/tags
17. AlmaLinux OS Foundation — `bind-dyndb-ldap` build tags (`11.11-4.el9`, `11.11-3.el9_6`, EL8 `11.6-6.el8_10`). https://git.almalinux.org/rpms/bind-dyndb-ldap/tags
18. AlmaLinux OS Foundation — `certmonger` build tags (`0.79.20-1.el9` stable; `0.79.21-1.el9` in `c9-beta`; EL10 0.79.21 changelog on the PKI python API). https://git.almalinux.org/rpms/certmonger/tags
19. AlmaLinux OS Foundation — `krb5` build tags (`1.21.1-10.el9_9.2`, `1.21.1-10.el9_8`; EL10 `1.21.3`). https://git.almalinux.org/rpms/krb5/tags
20. AlmaLinux OS Foundation — `ipa-healthcheck` build tags (`0.16-9.el9`, `c9-beta 0.19-1.el9`, EL8 `0.12-6.el8_10`). https://git.almalinux.org/rpms/ipa-healthcheck/tags
21. CentOS Stream 9 AppStream package metadata — `python3-ipaserver-4.13.4-1.el9` (Requires `python(abi) = 3.9`, files under `/usr/lib/python3.9/site-packages`, full package changelog incl. 4.12.2-11/-14 BIND 9.18/DoT entries, 4.13.0 "Rebase … for RHEL 9.8", 4.13.2/4.13.3 "Rebase … RHEL 9.9", 4.13.4 CVE fixes, "Pruning is enabled by default with RSN on RHEL 9.8", "IPU 9 -> 10: ipa-server breaks the in-place upgrade due to failed scriptlet"). http://ftp.us2.freshrpms.net/linux/RPM/centos-stream/9/appstream/x86_64/python3-ipaserver-4.13.4-1.el9.noarch.html
22. Red Hat Enterprise Linux 9 — *Installing and using dynamic programming languages*, ch. 1 "Introduction to Python" (Python 3.9 default, non-modular BaseOS RPM; 3.11 since 9.2; 3.12 since 9.4; unversioned `python` → 3.9). https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/installing_and_using_dynamic_programming_languages/assembly_introduction-to-python_installing-and-using-dynamic-programming-languages
23. Red Hat Developer — "Python 3.9 reaches end of life: What it means for RHEL users", 2025-12-04 (upstream Python 3.9 release cycle ended 2025-10-31). https://developers.redhat.com/articles/2025/12/04/python-39-reaches-end-life-what-it-means-rhel-users
24. FreeIPA — *FreeIPA 4.13.0* release notes (Modern WebUI beta; DoT/DoH options; LDAP system accounts; `ipa-idrange-fix`; RSNv3 and expired-cert removal by default; compat tree and NIS disabled by default; `--force-server`; 32-bit ID ranges; Samba 4.23). https://www.freeipa.org/release-notes/4-13-0.html
25. FreeIPA — *FreeIPA 4.13.2* release notes (highlights incl. "Fix RHEL 8.10 to RHEL 9.8 migration in FIPS mode", passwordless pre-auth fix, WebUI hardening). https://www.freeipa.org/release-notes/4-13-2.html
26. FreeIPA — *FreeIPA 4.13.4* release notes (CVE-2026-79678 and CVE-2026-76578; self-service ACI hardening and added permission checks). https://www.freeipa.org/release-notes/4-13-4.html
27. FreeIPA — *FreeIPA 4.12.0* release notes (new specialized FreeIPA-to-FreeIPA migration tool). https://www.freeipa.org/release-notes/4-12-0.html
28. Red Hat Customer Portal — "Module stream is missing in Red Hat Enterprise Linux 9 for Identity Management (IdM/IPA)" (verified 2024-06-13). https://access.redhat.com/solutions/6975292
29. Red Hat — RHBA-2026:18882, "ipa-healthcheck bug fix and enhancement update" for RHEL 9. https://access.redhat.com/errata/RHBA-2026:18882
30. Rocky Linux — repository index, `pub/rocky/9/AppStream/x86_64/os/Packages/i/` (`ipa-healthcheck-0.19-1.el9.noarch.rpm`). https://dl.rockylinux.org/pub/rocky/9/AppStream/x86_64/os/Packages/i/
31. AlmaLinux 9.8 AppStream package metadata — `ipa-healthcheck-0.19-1.el9` (built 2026-04-15). https://fr2.rpmfind.net/linux/RPM/almalinux/9.8/appstream/x86_64/ipa-healthcheck-0.19-1.el9.noarch.html
32. ELN package set (Content Resolver) — binary package `ipa-server` (`ipa-server-4.13.4-4.eln160` in AppStream for aarch64, ppc64le, s390x, x86_64). https://tiny.distro.builders/view-rpm--view-eln--ipa-server.html
33. ELN package set (Content Resolver) — binary package `ipa-server-trust-ad` (`ipa-server-trust-ad-4.13.4-4.eln160`, same four architectures). https://tiny.distro.builders/view-rpm--view-eln--ipa-server-trust-ad.html
