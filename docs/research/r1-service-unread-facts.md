# R1 service facts: FreeIPA KDC enctypes, HDFS audit durability, Ranger plugin properties, Trino listener exposure, Ranger's Hadoop baseline

**Research date:** 2026-12-03 (environment clock).
**Context:** Closes the five desk-researchable of the six unread R1 service facts handed from [Define base and FreeIPA-protected identity, authorization, and audit profiles](https://github.com/jayyu-asl/OpenDataHub/issues/28) to [Freeze R1 internal acceptance envelopes and evidence traceability](https://github.com/jayyu-asl/OpenDataHub/issues/31). Ticket: [Close the five desk-researchable R1 service facts](https://github.com/jayyu-asl/OpenDataHub/issues/70), part of the [Batch Lakehouse & HA release planning map](https://github.com/jayyu-asl/OpenDataHub/issues/23).

The sixth fact — whether the Ranger 2.9.0 Trino plugin built against `trino-spi` 451 behaves correctly against Trino 484 — is **not** researched here. It stays a named evidence blocker with an owner and a gate in the R1 acceptance ledger. Nothing in this file narrows it.

## Scope and evidence standard

Public upstream sources only: pinned source tags, pinned distribution package metadata, and the documentation set that belongs to the pinned release. No service was installed, no realm created, no NameNode started, no Ranger policy deployed, no Trino query executed. This is **not** a tested matrix, not ABI-compatibility evidence, not certification and not a support statement.

Markers on every claim:

- **D** — stated in the cited upstream documentation or source at the pinned tag, or read from pinned package metadata.
- **L** — an explicit upstream limitation or documented constraint (as distinct from a capability).
- **E** — researcher inference derived from D/L facts, not stated by any source.

Pinned identities used throughout (the R1 candidates named in the ticket, re-verified only where this study needed them):

| Component | Pinned identity examined | Tag / commit |
| --- | --- | --- |
| FreeIPA | upstream **4.13.4** and **4.9.13** | `release-4-13-4` = `ad8e56f5cc414fcaf54b468ebbc629192414a623`; `release-4-9-13` = `ed1dc6f963bdfa2441c3346e898908cf26d42244` |
| Apache Hadoop | **3.5.0** | `rel/release-3.5.0` = `dbcc7cd797100e6b32cd84f85b53a5193a5f9af0` |
| Apache Ranger | **2.9.0** | `release-ranger-2.9.0` = `0aad6958efb0bd40b1fcac28a7cab2837e80e20e` |
| Trino | **484** | `484` = `e2d50bb733e193607c44be84ad80ce2430ba1d01` |
| reload4j (Hadoop's log4j 1.2 implementation) | **1.2.22** (the version Hadoop 3.5.0 declares) | `v_1.2.22` |
| distribution packages | EL9 = Rocky Linux 9 AppStream/BaseOS; EL8 = Rocky Linux 8 AppStream/BaseOS | NEVRAs in the sources table |

## Answers at a glance

| # | Fact | One-line answer | Main citation |
| --- | --- | --- | --- |
| 1 | EL9 FreeIPA 4.13.4 KDC template and enctypes vs the EL8 4.9.13 stack | The `kdc.conf` template is byte-identical and the realm's enctype set is the same AES-and-Camellia list in both lines; what actually differs on EL9 is the host crypto policy overlay, which on EL9 excludes Camellia and, in FIPS mode, permits only the two AES-SHA2 types. | [S1](#sources), [S17](#sources) |
| 2 | Hadoop 3.5.0 default HDFS audit appender, buffering, loss behaviour | The shipped default is `hdfs.audit.logger=INFO,NullAppender` — HDFS audit records are discarded, with no file, no buffer and no queue; if an operator redirects them to the shipped `RollingFileAppender` recipe the write is synchronous and flushed per event but never fsynced, and a failing sink is reported once to stderr and then silently dropped while the NameNode keeps accepting RPCs. | [S20](#sources), [S30](#sources) |
| 3 | Ranger 2.9.0 plugin `install.properties` property names actually read, Trino and Hadoop plugins | `install.properties` is an installer input only: the enable scripts substitute its `POLICY_MGR_URL`, `REPOSITORY_NAME`, `COMPONENT_INSTALL_DIR_NAME`, `XAAUDIT.*` values into `ranger.plugin.<service>.*` and `xasecure.audit.*` XML properties, and the plugin reads only `ranger.plugin.<service>.policy.*` at runtime; for Trino the file must additionally be named by `ranger.plugin.config.resource`, which the Ranger installer does not write. | [S31](#sources), [S37](#sources), [S49](#sources) |
| 4 | Whether Trino 484 event listeners expose accessed catalogs/tables/columns | Yes — on `QueryCompletedEvent`, `getMetadata().getTables()` gives catalog/schema/table plus the analyzer's referenced columns (name and optional mask) and `getIoMetadata().getInputs()` gives the planned scan inputs with catalog/schema/table and the columns the connector was asked to read, per input; delivery is coordinator-side and best-effort, and a listener failure never fails the query. | [S52](#sources), [S56](#sources) |
| 5 | Ranger 2.9.0's declared Hadoop 3.4.2 against R1's Hadoop 3.5.0 | The declaration is a Maven property, `hadoop.version` = 3.4.2, used for compile-scope API and for the Hadoop client jars shipped in the plugin installer; it establishes the build/test baseline, not a supported-version range, and it says nothing about running the plugin on 3.5.0 — no source examined states that combination is tested. | [S46](#sources), [S47](#sources) |

## 1. FreeIPA 4.13.4 on EL9 versus 4.9.13 on EL8: KDC template and enctypes

**What is packaged.** EL9 ships `ipa-server-4.13.4-1.el9_9.1` and `-1.el9_9.2` in the Rocky 9 AppStream repository; EL8 ships `ipa-server-4.9.13-21.module+el8.10.0+40378+8be74c46.3` (module `idm:DL1`) in Rocky 8 AppStream. [S12, S13] **D** (package metadata).

**The KDC template is the same file in both tags.** `install/share/kdc.conf.template` at `release-4-13-4` and at `release-4-9-13` hash identically (SHA-256 `05ff72bff3479b63af04dbb95fa347b44106e823a63b8d7a8d1e73dc68827a5d`). It sets:

```text
[kdcdefaults]
 kdc_ports = 88
 kdc_tcp_ports = 88
 restrict_anonymous_to_tgt = true
 spake_preauth_kdc_challenge = edwards25519

[realms]
 $REALM = {
  master_key_type = $MASTER_KEY_TYPE
  supported_enctypes = $SUPPORTED_ENCTYPES
  max_life = 7d
  max_renewable_life = 14d
  ...
  default_principal_flags = +preauth
  ...
 }
```

**D** [S1, S2]. Both lines therefore ship the same ticket lifetimes (7 d / 14 d renewable), the same `+preauth` default, and the same SPAKE pre-authentication challenge group.

**The substituted enctype set is also the same list.** In 4.13.4 the values come from platform task hooks; in 4.9.13 they were module constants in `krbinstance.py`. Both produce, for a non-FIPS install:

- `supported_enctypes`: `aes256-sha2:special`, `aes128-sha2:special`, `aes256-sha2:normal`, `aes128-sha2:normal`, `aes256-cts:special`, `aes128-cts:special`, `aes256-cts:normal`, `aes128-cts:normal`, `camellia256-cts:special`, `camellia128-cts:special`, `camellia256-cts:normal`, `camellia128-cts:normal`
- default key-generation enctypes: `aes256-sha2:special`, `aes128-sha2:special`, `aes256-cts:special`, `aes128-cts:special`
- `master_key_type`: `aes256-sha2`

**D** [S3, S4, S5]. In other words: AES-256/128 with SHA-1 and SHA-2 PRFs, plus Camellia, are issued; RC4 and 3DES are not.

**Where 4.13.4 genuinely differs.** Four source-level changes, not enctype-content changes:

1. The lists are overridable hooks (`ipaplatform/base/tasks.py`) and the Red Hat platform hook filters out `camellia*` **only when FIPS is enabled** (`ipaplatform/redhat/tasks.py`). 4.9.13 reached the same FIPS outcome with an in-file `filter()` for `kdc.conf` and a `${FIPS}` comment prefix in the realm LDIF. **D** [S3, S4, S5, S7].
2. 4.13.4 writes the realm's LDAP enctype attributes (`krbSupportedEncSaltTypes`, `krbDefaultEncSaltTypes`) from those hooks at install time; 4.9.13 wrote the same attributes from a static `install/share/kerberos.ldif`. **D** [S6, S7]. Note that 4.9.13's static file spelled the Camellia entries `camellia128-cts-cmac`/`camellia256-cts-cmac` while `kdc.conf` got `camellia128-cts`/`camellia256-cts`; 4.13.4 emits the short spelling in both places. **D** [S5, S7].
3. 4.13.4 adds an upgrade step, `install/updates/50-krbenctypes.update`, that adds the current sets and **removes** `des3-hmac-sha1:special` from the supported set and `des3-hmac-sha1:special` plus `arcfour-hmac:special` from the default set. 4.9.13's update file only adds. This matters for a realm upgraded from an older line, not for a fresh realm — a fresh 4.9.13 realm already omits 3DES and RC4 from the LDAP attributes. **D** [S7, S8].
4. **Source defect, observed:** `get_removed_supported_enctypes()` returns `('des3-hmac-sha1:special')`, a string rather than a one-element tuple, and `ldapupdate.ldif_mod()` iterates its argument, so the generated update emits one `remove:` line per character instead of one per value. The same file returns a proper tuple for the default-set removal. **D** [S3, S9]. What an upgrade actually does when this update runs is **not established** here (**E**: the LDIF is malformed; whether 389-ds rejects the whole update, ignores the lines, or reports a per-line error was not tested).

**The EL9 RPM does not patch around any of this.** CentOS Stream 9 dist-git carries `freeipa.spec` at `IPA_VERSION 4.13.4` with 22 downstream patches; only two mention "enctype" anywhere in their text — one deletes an integration test (`0014-ipatests-remove-userspace-fake-FIPS-mode.patch`), the other adds `50-nis.update` to a Makefile list (`1004-Revert-Remove-NIS-server-support.patch`). No patch changes enctype generation or the KDC template. **D** [S10, S11].

**What actually differs on EL9 is the host crypto policy.** Both EL lines install `/etc/krb5.conf` with `includedir /etc/krb5.conf.d/` and ship the symlink `/etc/krb5.conf.d/crypto-policies -> /etc/crypto-policies/back-ends/krb5.config` (verified in `krb5-libs-1.21.1-10.el9_9.2` and `krb5-libs-1.18.2-34.el8_10.1`). FreeIPA overwrites `/etc/krb5.conf` from its own template, which also sets `includedir /etc/krb5.conf.d`, so the crypto-policy overlay survives on both lines. **D** [S14, S15, S16].

The `[libdefaults] permitted_enctypes` the policy writes differs:

| Policy | EL9 (`crypto-policies-20260714-1.git65b74f7.el9`) | EL8 (`crypto-policies-20230731-1.git3177e06.el8`) |
| --- | --- | --- |
| DEFAULT | aes256-sha2, aes128-sha2, aes256-cts, aes128-cts | same **plus** camellia256-cts-cmac, camellia128-cts-cmac |
| LEGACY | aes256-sha2, aes128-sha2, aes256-cts, aes128-cts | same **plus** both Camellia types |
| FIPS | aes256-sha2, aes128-sha2 **only** | aes256-sha2, aes128-sha2, aes256-cts, aes128-cts |
| FUTURE | aes256-sha2 only | aes256-sha2 plus camellia256-cts-cmac |

**D** [S17, S18]. **E**, the reconciliation worth carrying into the profile text: on EL9 the KDC is configured with Camellia and SHA-1-PRF AES types that the DEFAULT and LEGACY host policies forbid clients from using, and under FIPS EL9 the policy narrows to the two AES-SHA2 types while FreeIPA's own FIPS filtering only removes Camellia — so "the realm supports twelve enctype/salt combinations" is not the same statement as "a host on this OS may use them".

**One further 4.13 layout change.** 4.13.4's `krb5.conf.template` no longer carries `[realms]` or `[domain_realm]`; those move to `/etc/krb5.conf.d/freeipa-realm` (whose template also sets `auto_fast_armor = true`, which the 4.9.13 inline block did not), with `[plugins]` in `/etc/krb5.conf.d/freeipa-server` and `spake_preauth_groups` in `/etc/krb5.conf.d/freeipa`. 4.9.13 wrote `[realms]`/`[domain_realm]` inline in `/etc/krb5.conf`. **D** [S16, S19, S6]. Any R1 procedure that reads realm endpoints out of `/etc/krb5.conf` is reading the wrong file on EL9.

## 2. Hadoop 3.5.0: the default HDFS audit appender and its loss behaviour

**The shipped default discards audit records.** Quoted from the file the binary distribution installs as `etc/hadoop/log4j.properties` (`hadoop-common/src/main/conf` is copied to `/etc/hadoop` by `hadoop-dist.xml`; [S24]):

```text
hdfs.audit.logger=INFO,NullAppender
hdfs.audit.log.maxfilesize=256MB
hdfs.audit.log.maxbackupindex=20
log4j.logger.org.apache.hadoop.hdfs.server.namenode.FSNamesystem.audit=${hdfs.audit.logger}
log4j.additivity.org.apache.hadoop.hdfs.server.namenode.FSNamesystem.audit=false
log4j.appender.RFAAUDIT=org.apache.log4j.RollingFileAppender
log4j.appender.RFAAUDIT.File=${hadoop.log.dir}/hdfs-audit.log
...
```

**D** [S20]. The configured appender is `NullAppender`; `RFAAUDIT` is defined but unreferenced. `hadoop-env.sh` says the same thing from the operator's side: "For non-namenode daemons, the Java property must be set in the appropriate `_OPTS` if one wants something other than `INFO,NullAppender`" and shows `# export HDFS_AUDIT_LOGGER=INFO,NullAppender` as the default. **D** [S25]. The `hdfs` launcher wires `HDFS_AUDIT_LOGGER` to `-Dhdfs.audit.logger=` for the `namenode` and `secondarynamenode` subcommands only; the `datanode` subcommand does not pass it. **D** [S25].

**The audit path is still entered.** `FSNamesystem.isAuditEnabled()` returns `(!isDefaultAuditLogger || AUDIT_LOG.isInfoEnabled()) && !auditLoggers.isEmpty()` and `AUDIT_LOG` is the SLF4J logger `org.apache.hadoop.hdfs.server.namenode.FSNamesystem.audit`; with the default logger at INFO, the guard is satisfied, the event string is built, and the `NullAppender` drops it. **D** [S23]. The audit logger itself is selected by `dfs.namenode.audit.loggers`, whose default value is `default` — the log-system-backed logger, implemented by `DefaultAuditLogger`/`HdfsAuditLogger` and resolved to the `FSNamesystem.audit` logger. **D** [S21, S22].

**Consequence for R1, stated plainly:** with stock configuration there is no HDFS audit trail to lose, retain or ship anywhere. Everything below describes what happens once an operator sets `HDFS_AUDIT_LOGGER` (or `dfs.namenode.audit.loggers` plus appenders) explicitly.

**The natural operator recipe and its buffering.** The appender classes available are log4j 1.2 API implementations; Hadoop 3.5.0 declares `reload4j 1.2.22` and `log4j2 2.25.3` in `hadoop-project/pom.xml`. **D** [S27].

- `org.apache.log4j.RollingFileAppender` (the commented `RFAAUDIT` recipe): `WriterAppender.immediateFlush` defaults to `true`, so each event is written and flushed to the OS on the calling thread; `MaxFileSize` 256 MB and `MaxBackupIndex` 20 give the "cap space usage at 5gb" the file itself advertises. **D** [S20, S29].
- `org.apache.hadoop.hdfs.util.AsyncRFAAppender` (HDFS's own wrapper, and the recipe in HDFS's **test** properties): an `AsyncAppender` around a `RollingFileAppender`, with `org.apache.log4j.AsyncAppender` defaults of `bufferSize = 128` events and `blocking = true`; the HDFS test file exercises `blocking=false` with `bufferSize=256`. This file is a test resource, not the shipped default. **D** [S26, S28]. `hdfs-default.xml` in 3.5.0 exposes no `dfs.namenode.audit.log.*` async/queue property; the only audit knobs there are the logger list, the debug command list, token-tracking-id and remote-port. **D** [S21].

**Loss on restart.** With a plain file appender, records already written are flushed per event (`immediateFlush = true`) and survive a process restart; nothing is replayed. **E:** because reload4j flushes the Java writer rather than calling `FileChannel.force`/`fsync`, a host or kernel failure can still lose the tail that is in the page cache; a clean NameNode restart cannot. With the async wrapper, events in the 128-entry (or configured) queue at JVM exit are lost unless the appender is closed gracefully, and reload4j's `AsyncAppender` discards — and summarises — events when `blocking=false` and the queue is full. **D** [S28, S29] for the mechanics; **E** for the crash-window statement.

**Loss on sink failure.** reload4j routes every write exception through `QuietWriter.write()` into the appender's `ErrorHandler`; the default error handler is `OnlyOnceErrorHandler`, which logs the **first** failure to stderr and suppresses every later one. `AppenderSkeleton.doAppend` returns after `closed` is set. Because `additivity` is `false` for the audit logger, nothing else receives the record. **D** [S30]. Nothing in the NameNode RPC path waits for, acknowledges or fails on the audit write — the audit is not part of the operation's durability contract. **E** (derived: no such coupling appears in `FSNamesystem`'s audit call sites or in the appender's error path).

**Net audit-loss behaviour to write into the R1 envelope:** records can be lost at four documented points — discarded by the default `NullAppender`, dropped from an async queue, lost to a page-cache window before fsync, or silently swallowed after the first write error. No upstream mechanism distinguishes "no audit event happened" from "the audit event was dropped".

## 3. Ranger 2.9.0: which property names the Trino and Hadoop plugins actually read

**The short answer.** `install.properties` is not read by the plugin. It is read by the *installer* scripts, which substitute its placeholders into XML files; the plugin reads the XML. So the property names that matter at runtime are `ranger.plugin.<serviceType>.policy.*` and `xasecure.audit.*`; the names in `install.properties` are `POLICY_MGR_URL`, `REPOSITORY_NAME`, `COMPONENT_INSTALL_DIR_NAME`, `XAAUDIT.*`.

**Canonical runtime names.** `agents-common/.../RangerConfigConstants.java` at `release-ranger-2.9.0` declares:

| Constant | Property name |
| --- | --- |
| `RANGER_SERVICE_NAME` | `ranger.plugin.<ServiceType>.service.name` |
| `RANGER_PLUGIN_POLICY_SOURCE_IMPL` (default `org.apache.ranger.admin.client.RangerAdminRESTClient`) | `ranger.plugin.<ServiceType>.policy.source.impl` |
| `RANGER_PLUGIN_POLICY_REST_URL` | `ranger.plugin.<ServiceType>.policy.rest.url` |
| `RANGER_PLUGIN_REST_SSL_CONFIG_FILE` | `ranger.plugin.<ServiceType>.policy.rest.ssl.config.file` |
| `RANGER_PLUGIN_POLICY_POLLINVETERVALMS` | `ranger.plugin.<ServiceType>.policy.pollIntervalMs` |
| `RANGER_PLUGIN_POLICY_CACHE_DIR` | `ranger.plugin.<ServiceType>.policy.cache.dir` |
| `RANGER_PLUGIN_ADD_HADDOOP_AUTHORIZATION` | `xasecure.add-hadoop-authorization` |
| `RANGER_KEYSTORE_TYPE` | `ranger.keystore.file.type` |

**D** [S31]. The prefix is constructed, not configured: `RangerPluginConfig` sets `propertyPrefix = "ranger.plugin." + serviceType`. **D** [S32]. `RangerAdminRESTClient.init()` reads `<prefix>.policy.rest.url`, `.policy.rest.ssl.config.file`, `.access.cluster.name`, `.policy.rest.client.connection.timeoutMs` (default 120 s) and `.policy.rest.client.read.timeoutMs` (default 30 s); `PolicyRefresher` reads `<prefix>.policy.cache.dir` and `<prefix>.policy.pollIntervalMs` (default 30 s). **D** [S33, S34].

**Config file resolution order** (`RangerPluginConfig` constructor): classpath `ranger-<serviceType>-audit.xml`, then `ranger-<serviceType>-security.xml`, then `ranger-<serviceType>-policymgr-ssl.xml`; then service-name overrides; then each additional config file passed by the host integration; then programmatic overrides. **D** [S32].

### HDFS plugin (`hdfs-agent`, the Hadoop plugin)

Installer input file `hdfs-agent/scripts/install.properties` contains, with defaults: `POLICY_MGR_URL=` (empty), `REPOSITORY_NAME=` (empty), `COMPONENT_INSTALL_DIR_NAME=`, `XAAUDIT.SOLR.ENABLE=false`, `XAAUDIT.SOLR.URL=NONE`, `XAAUDIT.ELASTICSEARCH.ENABLE=false`, `XAAUDIT.HDFS.ENABLE=false` plus `XAAUDIT.HDFS.HDFS_DIR`/`FILE_SPOOL_DIR`, `XAAUDIT.HDFS.IS_ENABLED=false` and the V2 `XAAUDIT.HDFS.*` spool/rollover set, `XAAUDIT.LOG4J.ENABLE=false`, `XAAUDIT.AMAZON_CLOUDWATCH.ENABLE=false`, `SSL_KEYSTORE_FILE_PATH`, `SSL_KEYSTORE_PASSWORD`, `CUSTOM_COMPONENT_USER`. **D** [S40].

Those map 1:1 to runtime names through `conf/ranger-hdfs-security-changes.cfg`: `%REPOSITORY_NAME%` → `ranger.plugin.hdfs.service.name`, `%POLICY_MGR_URL%` → `ranger.plugin.hdfs.policy.rest.url`, `%POLICY_CACHE_FILE_PATH%` → `ranger.plugin.hdfs.policy.cache.dir`, plus `ranger.plugin.hdfs.policy.source.impl`, `.policy.rest.ssl.config.file`, `.policy.pollIntervalMs`, `.policy.rest.client.connection.timeoutMs` (120000), `.policy.rest.client.read.timeoutMs` (30000). **D** [S42]. The audit side maps `%XAAUDIT.SOLR.ENABLE%` → `xasecure.audit.destination.solr`, `%XAAUDIT.SOLR.URL%` → `xasecure.audit.destination.solr.urls`, `%XAAUDIT.HDFS.ENABLE%` → `xasecure.audit.destination.hdfs`, and so on. **D** [S43]. The installer performs the substitution with `org.apache.ranger.utils.install.XmlConfigChanger`, and only uses `create-if-not-exists` semantics — an existing property in the target XML is not overwritten. **D** [S44, S42].

**L:** because every mapping is `create-if-not-exists`, re-running the installer after changing `install.properties` does not update values that are already present in the XML; the operator must edit the XML or remove the property first. The script's own `diff`/`cp` path confirms the file is only replaced when the transformation changed it. **D** [S44].

### Trino plugin (`plugin-trino`)

Installer input `plugin-trino/scripts/install.properties`: `POLICY_MGR_URL=`, `REPOSITORY_NAME=`, `COMPONENT_INSTALL_DIR_NAME=../trino`, `XAAUDIT.SOLR.ENABLE=false` (plus `URL`, `USER`, `PASSWORD`, `ZOOKEEPER`, `FILE_SPOOL_DIR=/var/log/trino/audit/solr/spool`), `XAAUDIT.ELASTICSEARCH.ENABLE=false`, `XAAUDIT.HDFS.ENABLE=false` and the V2 `XAAUDIT.HDFS.*` set, `XAAUDIT.LOG4J.ENABLE=false`, `XAAUDIT.LOG4J.IS_ASYNC=false`, `XAAUDIT.AMAZON_CLOUDWATCH.ENABLE=false`, `SSL_KEYSTORE_FILE_PATH`, `CUSTOM_USER=trino`, `CUSTOM_GROUP=hadoop`. **D** [S35].

`conf/ranger-trino-security-changes.cfg` maps them to `ranger.plugin.trino.service.name`, `.policy.source.impl`, `.policy.rest.url`, `.policy.rest.ssl.config.file`, `.policy.pollIntervalMs`, `.policy.cache.dir`, `.policy.rest.client.connection.timeoutMs`, `.policy.rest.client.read.timeoutMs`. **D** [S37]. The file it writes into is `ranger-trino-security.xml` in Trino's `etc/`, whose shipped template shows `ranger.plugin.trino.service.name=trinoservice` and `ranger.plugin.trino.policy.rest.url=http://localhost:6080`. **D** [S36]. The audit template carries `xasecure.audit.is.enabled`, `xasecure.audit.hdfs.is.enabled`, `xasecure.audit.hdfs.async.max.queue.size=1048576`, `xasecure.audit.hdfs.async.max.flush.interval.ms=30000`, `xasecure.audit.solr.*`, `xasecure.audit.log4j.is.async=false`. **D** [S39].

**The Trino-specific gap.** Trino 484's own Ranger integration does **not** read `ranger.plugin.trino.policy.rest.url` directly. Its configuration keys are `ranger.service.name` (mandatory, `@NotEmpty`), `ranger.plugin.config.resource` (a list of paths to Ranger plugin configuration files) and `ranger.hadoop.config.resource`; those files are handed to `RangerPluginConfig("trino", serviceName, "trino", …, pluginConfigResource, …)`, which is where `ranger.plugin.trino.*` is finally read. **D** [S49, S50, S51]. The Ranger installer writes `access-control.properties` containing only `access-control.name=ranger` (and adds `-Dlogback.configurationFile` to `jvm.config` for its audit logger, plus the logback file). **D** [S38]. **E:** unless the operator also adds `ranger.plugin.config.resource=/path/to/etc/ranger-trino-security.xml`, the file the installer just wrote is not on Trino's classpath under the name the plugin looks for, so the plugin has no REST URL. This is an installer/documentation seam, not a behavioural claim about a running deployment; it is a real configuration step the R1 acceptance envelope must name.

## 4. Trino 484: which listener surface exposes accessed catalogs, tables and columns

**Yes, at query completion, on two different surfaces with different meanings.**

**Surface A — analyzed references: `QueryCompletedEvent.getMetadata().getTables()`.** `QueryMetadata` carries `List<TableInfo> tables` and `List<RoutineInfo> routines`; `io.trino.spi.eventlistener.TableInfo` exposes `getCatalog()`, `getSchema()`, `getTable()`, `getAuthorization()`, `getFilters()`, `getColumns()`, `isDirectlyReferenced()`, `getViewText()` and `getReferenceChain()`; `ColumnInfo` exposes `getColumn()` and an `Optional<String> getMask()`. **D** [S52]. The list is built by `Analysis.getReferencedTables()`: it walks the analyzed table registry, keeps only tables classified as input tables (`isInputTable`), and attaches the column names the analyzer resolved for that table, with the column mask expression rendered where one applies, plus row-filter expressions in `getFilters()`. **D** [S53]. Consequences, all mechanical:

- a `SELECT count(*)` resolves to the table with an **empty** column list (the analyzer registers the table with an empty reference set);
- `SELECT *` resolves to all of the table's columns (**E**: the analyzer expands `*` and registers a reference per column);
- tables that are only written to are not "input tables" and do not appear in `tables`; the written target is reported separately in `getIoMetadata().getOutput()`;
- the view text and the reference chain are available, so a view-mediated read can be traced back.

**Surface B — planned scan inputs: `QueryCompletedEvent.getIoMetadata().getInputs()`.** `QueryIOMetadata` holds `List<QueryInputMetadata>`; each entry exposes `getConnectorName()`, `getCatalogName()`, `getSchema()`, `getTable()`, `getCatalogVersion()`, `getColumns()` (name and type), `getConnectorInfo()`, `getConnectorMetrics()`, `getPhysicalInputBytes()` and `getPhysicalInputRows()`. **D** [S52]. It is built from the plan: `InputExtractor` visits `TableScanNode`/`IndexSourceNode`, resolves the table name and, for each assigned `ColumnHandle`, the column's name and type. **D** [S54], [S55]. So this surface reports what the connector was asked to read, with physical byte/row counts, and it is a different set from Surface A: a scan can be assigned a column the statement never referenced (row filters, sorting, masks), and a table with zero assigned columns still appears with an empty column list. **D** [S54]; **E** for the per-connector divergence.

**What the requested column-level detail is** is column *identity* (`name(type)`), the mask expression if one is applied, and the analyzer's filters — never values, never row counts, never per-row decisions.

**Other listener fields worth naming.** `QueryCompletedEvent` also exposes `getContext()` (identity, client address, user agent, catalog/schema defaults), `getStatistics()`, `getFailureInfo()`, `getWarnings()`, `getCreateTime()`, `getExecutionStartTime()`, `getEndTime()`, and `getSelectColumnsLineageInfo()` which maps output columns back to source `ColumnDetail`s. **D** [S52]. `QueryCreatedEvent` carries the same `QueryMetadata` plus `QueryContext`; it has no I/O statistics and no outcome. **D** [S52].

**Which listener surface, concretely.** An `EventListener` plugin registered through `EventListenerFactory` and configured in `etc/event-listener.properties` (or several files via `event-listener.config-files`) receives `queryCreated` and `queryCompleted`. **D** [S57]. Delivery is coordinator-side and synchronous on the completion path, and `EventListenerManager` wraps each listener call in `try/catch (Throwable)` and logs a warning — **a failing listener never fails the query, and a dropped event leaves no trace beyond that warning**. **D** [S56]. The Trino-bundled Ranger access control uses exactly this channel for its own purposes: `RangerTrinoEventListener` keeps created queries in a map so access checks can attach client address, query text, client type and query time to the Ranger audit event. **D** [S50].

**L / E:** the listener surface gives no per-operation access *decision* stream. Denials surface as query failure information, not as listener events; row-level access, and whether the policy engine actually evaluated a given column, live in the access-control implementation and its audit handler, not in `EventListener`.

## 5. Ranger 2.9.0's declared Hadoop 3.4.2 against R1's Hadoop 3.5.0

**What is declared.** Ranger's root `pom.xml` at `release-ranger-2.9.0` sets `<hadoop.version>3.4.2</hadoop.version>` and manages `hadoop-client-api`, `hadoop-client-runtime`, `hadoop-mapreduce-client-core` and `hadoop-yarn-common` at that property. **D** [S46]. The HDFS plugin module depends on `org.apache.hadoop:hadoop-common` and `org.apache.hadoop:hadoop-hdfs` at `${hadoop.version}` with wildcard exclusions of transitive dependencies, and on `hadoop-minicluster` at the same version in **test** scope. **D** [S45]. The shim module depends on `hadoop-hdfs` at the same property and on `ranger-plugin-classloader`. **D** [S48].

**What the declaration establishes.**

1. The 3.4.2 API is the compile baseline for the plugin code, and the only Hadoop the module's own tests are built against (`hadoop-minicluster` 3.4.2, test scope). **D** [S45].
2. The plugin *installer* ships Hadoop client jars: `distro/src/main/assembly/hdfs-agent.xml` places `hadoop-auth`, `hadoop-client-api`, `hadoop-client-runtime` at `${hadoop.version}` and `hadoop-shaded-guava` 1.4.0 into `install/lib`, and does **not** include Hadoop jars in the runtime plugin directory `lib/ranger-hdfs-plugin-impl`. **D** [S47]. So 3.4.2 client jars are present for the installer's own tooling while the enforcement classes are resolved from the host NameNode's classpath.
3. Nothing else. **D**, by absence: no compatibility table, version range or "tested with" statement for Hadoop 3.5.x appears in the POM, the assembly descriptors or the 2.9.0 plugin documentation examined.

**What the declaration does not establish.** All **L/E**:

- **Not binary compatibility.** A Maven property is a build input. Moving the host from 3.4.2 to 3.5.0 changes the classes the plugin links against at runtime; nothing in the sources states that the 3.4.2-compiled API surface survives Hadoop 3.5.0's removals. Hadoop 3.5.0 does document removals — HADOOP-18487 makes `protobuf-2.5` an optional runtime dependency and omits it from the distribution directory, and HADOOP-19696 moves the cloud connectors to `share/hadoop/tools/lib` — and those are exactly the kind of change a `provided`-style plugin would feel. **D** for the removals [S59]; **E** for the impact on Ranger.
- **Not a supported-version statement.** "Compiled against 3.4.2" is not "supports 3.4.2 and later", and upstream publishes no supported-Hadoop matrix for the plugin.
- **Not a runtime-classpath statement.** Because the Hadoop jars are not in the plugin's runtime lib directory, the version that actually supplies `org.apache.hadoop.*` to the enforcement path is whatever the NameNode runs — 3.5.0 in R1. Whether every method Ranger's HDFS plugin calls still exists with the same signature in 3.5.0 was **not** verified here; that is an operational/ABI check, not desk research.
- **Not a Java statement.** Ranger 2.9.0 targets Java 8 bytecode: the root POM sets `java.version.required` and `javac.source`/`javac.target` to `1.8`. **D** [S46]. Hadoop 3.5.0's own release overview states "On the server side, Java 17 is required". **D** [S58]. A NameNode on Java 17 loads Java 8 bytecode without difficulty in general, but no source examined states that this plugin has been run on a Java 17 Hadoop 3.5.0 daemon. **E.**
- **Not evidence about the Hive plugin's baseline.** The Hive Ranger plugin is a separate module with its own Hadoop/Hive property set; this study did not re-derive it.

## Sources

Retrieval date 2026-12-03. `<Tag>` means the file was read at the stated tag or from the stated package, never from a rolling branch.

| ID | Source | Pinned identity | URL |
| --- | --- | --- | --- |
| S1 | FreeIPA `install/share/kdc.conf.template` | `release-4-13-4`, SHA-256 `05ff72bf…` | https://raw.githubusercontent.com/freeipa/freeipa/release-4-13-4/install/share/kdc.conf.template |
| S2 | FreeIPA `install/share/kdc.conf.template` | `release-4-9-13`, same SHA-256 | https://raw.githubusercontent.com/freeipa/freeipa/release-4-9-13/install/share/kdc.conf.template |
| S3 | FreeIPA `ipaplatform/base/tasks.py` — enctype hooks, including `get_removed_supported_enctypes` | `release-4-13-4` | https://github.com/freeipa/freeipa/blob/release-4-13-4/ipaplatform/base/tasks.py |
| S4 | FreeIPA `ipaplatform/redhat/tasks.py` — FIPS Camellia filter | `release-4-13-4` | https://github.com/freeipa/freeipa/blob/release-4-13-4/ipaplatform/redhat/tasks.py |
| S5 | FreeIPA `ipaserver/install/krbinstance.py` — hard-coded `SUPPORTED_ENCTYPES`/`MASTER_KEY_TYPE`, FIPS filter | `release-4-9-13` | https://github.com/freeipa/freeipa/blob/release-4-9-13/ipaserver/install/krbinstance.py |
| S6 | FreeIPA `ipaserver/install/krbinstance.py` — LDIF enctype substitution, `krb5.conf.d` snippet writes | `release-4-13-4` | https://github.com/freeipa/freeipa/blob/release-4-13-4/ipaserver/install/krbinstance.py |
| S7 | FreeIPA `install/share/kerberos.ldif` | `release-4-9-13` and `release-4-13-4` | https://github.com/freeipa/freeipa/blob/release-4-13-4/install/share/kerberos.ldif |
| S8 | FreeIPA `install/updates/50-krbenctypes.update` | `release-4-13-4` | https://github.com/freeipa/freeipa/blob/release-4-13-4/install/updates/50-krbenctypes.update |
| S9 | FreeIPA `ipaserver/install/ldapupdate.py` — `ldif_mod`, `get_sub_dict` | `release-4-13-4` | https://github.com/freeipa/freeipa/blob/release-4-13-4/ipaserver/install/ldapupdate.py |
| S10 | CentOS Stream 9 dist-git `freeipa.spec` (`IPA_VERSION 4.13.4`, 22 patches) | `c9s` branch, project `redhat/centos-stream/rpms/ipa` | https://gitlab.com/redhat/centos-stream/rpms/ipa/-/blob/c9s/freeipa.spec |
| S11 | Downstream patches `0014-ipatests-remove-userspace-fake-FIPS-mode.patch`, `1004-Revert-Remove-NIS-server-support.patch` | `c9s` | https://gitlab.com/redhat/centos-stream/rpms/ipa/-/tree/c9s |
| S12 | Rocky Linux 9 AppStream `Packages/i/` — `ipa-server-4.13.4-1.el9_9.1`, `-1.el9_9.2` | as listed 2026-12-03 | https://dl.rockylinux.org/pub/rocky/9/AppStream/x86_64/os/Packages/i/ |
| S13 | Rocky Linux 8 AppStream `Packages/i/` — `ipa-server-4.9.13-21.module+el8.10.0+40378+8be74c46.3` | as listed 2026-12-03 | https://dl.rockylinux.org/pub/rocky/8/AppStream/x86_64/os/Packages/i/ |
| S14 | Rocky 9 `krb5-libs-1.21.1-10.el9_9.2` — `/etc/krb5.conf` `includedir`, `/etc/krb5.conf.d/crypto-policies` symlink | package contents, extracted 2026-12-03 | https://dl.rockylinux.org/pub/rocky/9/BaseOS/x86_64/os/Packages/k/ |
| S15 | Rocky 8 `krb5-libs-1.18.2-34.el8_10.1` — same two facts | package contents, extracted 2026-12-03 | https://dl.rockylinux.org/pub/rocky/8/BaseOS/x86_64/os/Packages/k/ |
| S16 | FreeIPA `install/share/krb5.conf.template` | `release-4-13-4` and `release-4-9-13` | https://github.com/freeipa/freeipa/blob/release-4-13-4/install/share/krb5.conf.template |
| S17 | Rocky 9 `crypto-policies-20260714-1.git65b74f7.el9` — `back-ends/{DEFAULT,LEGACY,FIPS,FUTURE}/krb5.config` | package contents, extracted 2026-12-03 | https://dl.rockylinux.org/pub/rocky/9/BaseOS/x86_64/os/Packages/c/ |
| S18 | Rocky 8 `crypto-policies-20230731-1.git3177e06.el8` — same four files | package contents, extracted 2026-12-03 | https://dl.rockylinux.org/pub/rocky/8/BaseOS/x86_64/os/Packages/c/ |
| S19 | FreeIPA `client/share/freeipa-realm.template`, `client/share/freeipa.template` | `release-4-13-4` | https://github.com/freeipa/freeipa/blob/release-4-13-4/client/share/freeipa-realm.template |
| S20 | Hadoop `hadoop-common/src/main/conf/log4j.properties` — `hdfs.audit.logger`, `RFAAUDIT` | `rel/release-3.5.0` | https://github.com/apache/hadoop/blob/rel/release-3.5.0/hadoop-common-project/hadoop-common/src/main/conf/log4j.properties |
| S21 | Hadoop `hadoop-hdfs/src/main/resources/hdfs-default.xml` — `dfs.namenode.audit.loggers`, audit debug/tracking properties | `rel/release-3.5.0` | https://github.com/apache/hadoop/blob/rel/release-3.5.0/hadoop-hdfs-project/hadoop-hdfs/src/main/resources/hdfs-default.xml |
| S22 | Hadoop `AuditLogger.java`, `DefaultAuditLogger.java`, `HdfsAuditLogger.java` — audit-logger contract | `rel/release-3.5.0` | https://github.com/apache/hadoop/tree/rel/release-3.5.0/hadoop-hdfs-project/hadoop-hdfs/src/main/java/org/apache/hadoop/hdfs/server/namenode |
| S23 | Hadoop `FSNamesystem.java` — `AUDIT_LOG` logger, `isAuditEnabled()`, `initAuditLoggers` | `rel/release-3.5.0` | https://github.com/apache/hadoop/blob/rel/release-3.5.0/hadoop-hdfs-project/hadoop-hdfs/src/main/java/org/apache/hadoop/hdfs/server/namenode/FSNamesystem.java |
| S24 | Hadoop `hadoop-dist.xml` — `src/main/conf` → `/etc/hadoop` | `rel/release-3.5.0` | https://github.com/apache/hadoop/blob/rel/release-3.5.0/hadoop-assemblies/src/main/resources/assemblies/hadoop-dist.xml |
| S25 | Hadoop `hdfs` launcher (`HDFS_AUDIT_LOGGER`) and `hadoop-env.sh` audit comment | `rel/release-3.5.0` | https://github.com/apache/hadoop/blob/rel/release-3.5.0/hadoop-hdfs-project/hadoop-hdfs/src/main/bin/hdfs |
| S26 | Hadoop `hadoop-hdfs/src/test/resources/log4j.properties` — `AsyncRFAAppender`, `blocking=false`, `bufferSize=256` | `rel/release-3.5.0` (test resource) | https://github.com/apache/hadoop/blob/rel/release-3.5.0/hadoop-hdfs-project/hadoop-hdfs/src/test/resources/log4j.properties |
| S27 | Hadoop `hadoop-project/pom.xml` — `reload4j.version` 1.2.22, `log4j2.version` 2.25.3 | `rel/release-3.5.0` | https://github.com/apache/hadoop/blob/rel/release-3.5.0/hadoop-project/pom.xml |
| S28 | reload4j `AsyncAppender` — `DEFAULT_BUFFER_SIZE = 128`, `blocking = true`, discard map | `v_1.2.22` | https://github.com/qos-ch/reload4j/blob/v_1.2.22/src/main/java/org/apache/log4j/AsyncAppender.java |
| S29 | reload4j `WriterAppender` (`immediateFlush = true`), `FileAppender`, `RollingFileAppender` | `v_1.2.22` | https://github.com/qos-ch/reload4j/blob/v_1.2.22/src/main/java/org/apache/log4j/WriterAppender.java |
| S30 | reload4j `QuietWriter.write()`, `AppenderSkeleton.doAppend`, `helpers/OnlyOnceErrorHandler` | `v_1.2.22` | https://github.com/qos-ch/reload4j/blob/v_1.2.22/src/main/java/org/apache/log4j/helpers/QuietWriter.java |
| S31 | Ranger `agents-common/.../RangerConfigConstants.java` — canonical property names | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/agents-common/src/main/java/org/apache/ranger/authorization/hadoop/config/RangerConfigConstants.java |
| S32 | Ranger `agents-common/.../RangerPluginConfig.java` — prefix, resource load order | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/agents-common/src/main/java/org/apache/ranger/authorization/hadoop/config/RangerPluginConfig.java |
| S33 | Ranger `agents-common/.../RangerAdminRESTClient.java` — `.policy.rest.url` and neighbours | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/agents-common/src/main/java/org/apache/ranger/admin/client/RangerAdminRESTClient.java |
| S34 | Ranger `agents-common/.../PolicyRefresher.java` — `.policy.cache.dir`, `.policy.pollIntervalMs` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/agents-common/src/main/java/org/apache/ranger/plugin/util/PolicyRefresher.java |
| S35 | Ranger `plugin-trino/scripts/install.properties` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/plugin-trino/scripts/install.properties |
| S36 | Ranger `plugin-trino/conf/ranger-trino-security.xml` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/plugin-trino/conf/ranger-trino-security.xml |
| S37 | Ranger `plugin-trino/conf/ranger-trino-security-changes.cfg` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/plugin-trino/conf/ranger-trino-security-changes.cfg |
| S38 | Ranger `plugin-trino/scripts/enable-trino-plugin.sh` — `access-control.properties`, logback wiring | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/plugin-trino/scripts/enable-trino-plugin.sh |
| S39 | Ranger `plugin-trino/conf/ranger-trino-audit.xml`, `ranger-trino-audit-changes.cfg` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/plugin-trino/conf/ranger-trino-audit.xml |
| S40 | Ranger `hdfs-agent/scripts/install.properties` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/hdfs-agent/scripts/install.properties |
| S41 | Ranger `hdfs-agent/conf/ranger-hdfs-security.xml` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/hdfs-agent/conf/ranger-hdfs-security.xml |
| S42 | Ranger `hdfs-agent/conf/ranger-hdfs-security-changes.cfg` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/hdfs-agent/conf/ranger-hdfs-security-changes.cfg |
| S43 | Ranger `hdfs-agent/conf/ranger-hdfs-audit-changes.cfg` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/hdfs-agent/conf/ranger-hdfs-audit-changes.cfg |
| S44 | Ranger `hdfs-agent/scripts/install.sh` — `XmlConfigChanger`, backup/replace semantics | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/hdfs-agent/scripts/install.sh |
| S45 | Ranger `hdfs-agent/pom.xml` — `${hadoop.version}` deps, `hadoop-minicluster` test scope | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/hdfs-agent/pom.xml |
| S46 | Ranger root `pom.xml` — `hadoop.version` 3.4.2, managed Hadoop artifacts | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/pom.xml |
| S47 | Ranger `distro/src/main/assembly/hdfs-agent.xml` — Hadoop client jars in `install/lib` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/distro/src/main/assembly/hdfs-agent.xml |
| S48 | Ranger `ranger-hdfs-plugin-shim/pom.xml` | `release-ranger-2.9.0` | https://github.com/apache/ranger/blob/release-ranger-2.9.0/ranger-hdfs-plugin-shim/pom.xml |
| S49 | Trino `plugin/trino-ranger/.../RangerConfig.java` — `ranger.service.name`, `ranger.plugin.config.resource` | `484` | https://github.com/trinodb/trino/blob/484/plugin/trino-ranger/src/main/java/io/trino/plugin/ranger/RangerConfig.java |
| S50 | Trino `RangerSystemAccessControl.java`, `ApacheRangerPlugin.java`, `RangerSystemAccessControlFactory.java`, `RangerTrinoEventListener.java` | `484` | https://github.com/trinodb/trino/tree/484/plugin/trino-ranger/src/main/java/io/trino/plugin/ranger |
| S51 | Trino documentation, Ranger access control (`ranger.service.name`, `ranger.plugin.config.resource`, `ranger.plugin.trino.policy.rest.url` example) | `484` docs | https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/security/ranger-access-control.md |
| S52 | Trino SPI `eventlistener` package — `QueryCompletedEvent`, `QueryCreatedEvent`, `QueryMetadata`, `TableInfo`, `ColumnInfo`, `QueryIOMetadata`, `QueryInputMetadata`, `EventListener` | `484` | https://github.com/trinodb/trino/tree/484/core/trino-spi/src/main/java/io/trino/spi/eventlistener |
| S53 | Trino `Analysis.getReferencedTables()` — input-table filter, column references, masks, row filters | `484` | https://github.com/trinodb/trino/blob/484/core/trino-main/src/main/java/io/trino/sql/analyzer/Analysis.java |
| S54 | Trino `InputExtractor` — table name and assigned columns per scan | `484` | https://github.com/trinodb/trino/blob/484/core/trino-main/src/main/java/io/trino/sql/planner/InputExtractor.java |
| S55 | Trino `QueryMonitor` — event construction, `QueryIOMetadata`, `createQueryMetadata` | `484` | https://github.com/trinodb/trino/blob/484/core/trino-main/src/main/java/io/trino/event/QueryMonitor.java |
| S56 | Trino `EventListenerManager` — coordinator-only delivery, swallowed listener failures | `484` | https://github.com/trinodb/trino/blob/484/core/trino-main/src/main/java/io/trino/eventlistener/EventListenerManager.java |
| S57 | Trino documentation, event listener plugin and `event-listener.properties` | `484` docs | https://github.com/trinodb/trino/blob/484/docs/src/main/sphinx/develop/event-listener.md |
| S58 | Apache Hadoop 3.5.0 overview — "On the server side, Java 17 is required" | 3.5.0 site | https://hadoop.apache.org/docs/r3.5.0/ |
| S59 | Apache Hadoop 3.5.0 release notes — HADOOP-18487 (protobuf 2.5 optional, omitted from the distribution), HADOOP-19696 (cloud connectors moved to `share/hadoop/tools/lib`) | 3.5.0 site | https://hadoop.apache.org/docs/r3.5.0/hadoop-project-dist/hadoop-common/release/3.5.0/RELEASENOTES.3.5.0.html |

## What this does not establish

- **No operational evidence.** No FreeIPA realm was installed or upgraded, no KDC was started, no `kadmin` request was made, no NameNode logged anything, no Ranger Admin or plugin was deployed, no policy was evaluated, no Trino query was executed and no event listener was loaded. Every claim above is read from a pinned file or a pinned package's contents.
- **No compatibility, ABI, certification or support statement.** In particular, "Ranger 2.9.0 compiled against Hadoop 3.4.2 runs on Hadoop 3.5.0" and "the Ranger Trino plugin works against Trino 484" are **not** established here — the first is untested, the second is the sixth fact and stays a named evidence blocker.
- **No assertion that any configuration described here is the R1 configuration.** The `RollingFileAppender` recipe, the async wrapper, the Solr/HDFS/Elasticsearch audit destinations and the `xasecure.audit.*` defaults are upstream defaults and upstream examples. Picking them is a product decision, not a research finding.
- **No audit-durability guarantee.** The facts above bound where records can be lost; they do not measure loss, and no ordering, acknowledgement or replay mechanism was verified.
- **No evidence that event-listener output is complete.** Surface A and Surface B are both derived from the analyzer and the plan, not from a storage-level read log. Column identity is exposed; row-level or per-value access is not.
- **No packaging, licence or redistribution conclusion** for any artifact named here.
- **No R1 acceptance evidence.** Nothing here substitutes for the ledger entries the R1 acceptance envelope requires; where this file supplies a fact, the ledger still needs its own reproducible fixture and observed output.

## Residual uncertainty, per fact

1. **FreeIPA.** Which crypto policy a given EL9 host actually runs (`DEFAULT` is assumed, not observed); whether the malformed `des3-hmac-sha1:special` removal in `50-krbenctypes.update` aborts, is ignored, or partially applies on a real upgrade; whether RHEL 9's own `ipa` build differs from the c9s patch set beyond the 22 patches inspected; whether the EL8 `ipa` 4.9.13 RPM carries downstream patches to enctype handling (not inspected); behaviour of Camellia on an EL9 host whose policy is switched to `LEGACY`. Also: `ipa-server` on EL9 is at `-1.el9_9.1`/`-1.el9_9.2` while the c9s spec inspected carries `Release: 2`, i.e. the exact build was not matched file-for-file to the tag.
2. **Hadoop audit.** The rollover-failure path of `RollingFileAppender` (rename/permission failure) was not traced line by line; whether reload4j's `AsyncAppender` drains its queue on `close()` was not re-verified beyond the class's own shutdown code; nothing was measured, so no loss rate, buffer occupancy or fsync window is claimed.
3. **Ranger plugin properties.** The Hive/HMS and YARN plugin property sets were not re-verified in this pass (Hive's `install.properties` carries the same `POLICY_MGR_URL`/`REPOSITORY_NAME` shape, but its `-changes.cfg` mappings were not read); whether Trino's `ranger.plugin.config.resource` omission is caught at startup with a clear error or a policy-less failure was not verified; the published `ranger-2.9.0-trino-plugin.tar.gz` binary contents were not compared with the tag's source tree.
4. **Trino listeners.** Column lists reflect the analyzer's references and the plan's assigned columns; the exact superset/subset relationship for a given connector (for example a connector that projects additional columns for deletion vectors or row filters) was not verified per connector. Whether a listener is invoked for queries that fail before completion, and with which fields, was read from `QueryMonitor` but not exercised.
5. **Ranger/Hadoop.** No Hadoop 3.5.0 API-removal list was checked against the symbols Ranger 2.9.0's HDFS plugin actually calls; no classpath ordering test was performed; the Hive plugin's Hadoop baseline is a separate question.
