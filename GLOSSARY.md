# OpenDataHub

A reusable data platform product for private enterprise environments, packaging component capabilities for customer-specific deployments.

## Language

**Data Hub**:
The reusable platform product delivered into different customers' private environments, rather than a single customer's dataset or application.
_Avoid_: Log Archive System (as a synonym for the entire platform)

**Platform Distribution**:
A versioned collection of component capabilities with an explicit support boundary, not all of which must be deployed by every customer.
_Avoid_: Full Installation Bundle (as a synonym for the distribution)

**Component Bundle**:
A separately versioned delivery unit for one platform component, selected as part of a Platform Distribution. Its activation is distinct from the version actually running and does not itself establish a safe data or metadata rollback.
_Avoid_: Cloudera Parcel (when implying Cloudera Manager compatibility)

**Customer Deployment**:
A selection of platform capabilities deployed to meet a particular customer's needs; a concrete use of a Platform Distribution.
_Avoid_: Platform Distribution (when referring to a single customer's deployment)

**Customer Organization**:
The organization that owns a Customer Deployment and its data, distinct from the people who deliver, operate, or use it.
_Avoid_: User (when referring to the customer organization)

**Platform Identity**:
The canonical identity of a person or workload within a Customer Organization, to which protocol-specific accounts and principals are explicitly mapped across a Customer Deployment. A shared identity does not imply identical permissions across clusters or services.
_Avoid_: Protocol Account (when referring to the cross-service identity)

**Deployment Environment**:
An operating context, such as development, test or production, used to describe separate deployment or infrastructure needs. It is not a management object or permission scope.
_Avoid_: Managed Cluster (when referring only to an operating context)

**Managed Cluster**:
A registered group of Managed Services addressed and authorized as a unit under one Customer Organization's Manager.
_Avoid_: YARN Queue (as a synonym for a Managed Cluster)

**Managed Service**:
A deployed platform component whose lifecycle is within the Data Hub's management responsibility, whether newly deployed or explicitly adopted from an existing environment.
_Avoid_: Connected Service (when implying lifecycle-management responsibility)

**Business-Owned Object**:
An object whose meaning and maintenance stay with the customer's business — a table's contents, a pipeline or its schedule, a report, a business approval — and therefore outside the Data Hub's management responsibility. The platform maintains the components and may run an admitted native operation when an operator asks for it, but it does not decide when the object is maintained, does not schedule or pause the customer's jobs, and does not gate the customer's own maintenance of it. Its refusal to act is a refusal of its own operation, never of the business workload.
_Avoid_: Managed data (when implying platform ownership of the object), business reference task (a platform-provided workload, which the platform does not offer)

**Service Role**:
A named type of operational responsibility within a Managed Service, such as a NameNode or DataNode, distinct from an authorization role.
_Avoid_: Permission Role (when referring to a service's operational responsibility)

**Service Role Instance**:
A concrete deployment of a Service Role within one Managed Service on a host. It need not be a long-running process.
_Avoid_: Managed Service (when referring to only one deployed role)

**Role Configuration Group**:
A shared configuration baseline for instances of the same Service Role within a Managed Service.
_Avoid_: Host Group, Authorization Group

**Native Snippet**:
One key and one value entered for one Service Role Instance above the Role Configuration Group's baseline and overrides, validated against the same typed surface a modelled value is, tagged native wherever it is shown and recorded as native in the audit. It carries no file, no path to import and no free-form command: a whole configuration file has no entry point.
_Avoid_: advanced override (when implying it is unvalidated), custom configuration file, escape hatch

**Desired Configuration State**:
The digest of each configuration file the recorded version of a Role Configuration Group renders for one Service Role Instance, before anything is placed on a host.
_Avoid_: Target configuration (when implying the value on the host), current configuration

**Distributed Configuration State**:
The digest of each configuration file the manager placed on the host for that Service Role Instance, staged under the manager's home and installed from there through the emitted literal entry.
_Avoid_: Installed configuration (when implying the file is what the process serves), applied configuration

**Effective Configuration State**:
What the host has: the digest read back from the configuration file, together with the component's own report where the definition declares an `effective_probe`, and `report: none` where it does not. It is never inferred from staleness.
_Avoid_: Live configuration (when the process has not restarted yet), running configuration

**Configuration Drift**:
One configuration file of one Service Role Instance whose observed digest differs from the digest that change version distributed. It is recorded per instance and file with the expected and the observed digest, detected by every verification and on demand, and restored only by an explicit action that names the observed digest it confirms, carries its own operation and its own audit record. A distribution refuses while drift is open.
_Avoid_: change (which is a recorded version), out of sync, config error

**Pending Restart**:
The state of a Service Role Instance whose configuration has been distributed but whose restart has not been observed. It stays true until the Agent's restart intent completes, and a query says so instead of reporting the change as done.
_Avoid_: Applied (when the process still serves the old configuration), in flight

**Service Adoption**:
The explicit entry of an existing service into the Data Hub's lifecycle-management responsibility under supported compatibility conditions.
_Avoid_: Service Connection (when implying adoption rather than access)

**Service Offboarding**:
The explicit exit of a Managed Service from the Data Hub's lifecycle-management responsibility through an agreed handover of control and operating responsibility. It does not itself imply stopping the service or deleting its data.
_Avoid_: Service Deletion (when referring only to withdrawal from management)

**Management Operation**:
An authorized, scoped management action together with its attributable execution history, including partial or unresolved outcomes. It is not necessarily a single command or an atomic transaction.
_Avoid_: Shell Command (when referring to the complete platform-managed action)

**Target Intent**:
The end state one Management Operation requires of one target, together with the native observation that would prove it, held independently of any execution attempt.
_Avoid_: Desired State (when referring to configured values rather than an operation's target-specific end state)

**Operation Attempt**:
One authorized execution of a Target Intent by one named holder under one Fencing Value, recorded as delivery history rather than as the record from which an outcome is decided.
_Avoid_: Task, Job (when implying autonomous scheduling or independent completion)

**Attempt Lease**:
The durable, renewable, database-held right to drive one Target Intent until an expiry judged on the database clock; it is neither a connection nor a process lifetime.
_Avoid_: Lock, Heartbeat (when implying connection or process liveness)

**Fencing Value**:
A per-target number that increases only when ownership of a Target Intent moves, so that a result produced under an earlier value is evidence rather than an outcome.
_Avoid_: Attempt Number (when implying mere counting rather than exclusion of stale authority)

**Observation**:
A recorded native fact about a target's actual state, attributed to the source that observed it at a recorded time, from which a management outcome is decided. It is one type wherever it appears: the value an Adapter returns, the evidence an Operation Attempt records and the row the operation record carries are the same Observation — operation, probe, observed state, whether the declared success probe is satisfied, and the digest of the evidence — so evidence is never translated between them.
_Avoid_: Result, Status (when implying the reply to a command rather than observed state)

**Unresolved Outcome**:
A recorded management outcome in which native effects cannot be proven either way, distinct from failure, from completion and from work that never started.
_Avoid_: Failed (when the effect is merely unknown), Pending (when the work is not queued)

**Controller Epoch**:
A monotonic number recording which controller instance may write management state and until when; a controller without a current epoch reads and diagnoses only, and its results are evidence rather than outcomes.
_Avoid_: Leader Term, Ownership Flag

**Enrollment Token**:
A single-use, short-lived authorization record bound to one inventory host's DNS name and SSH host-key fingerprint, used by that host to complete initial Agent enrollment.
_Avoid_: Bootstrap Password, Join Secret

**Managed Keystore**:
The protected store for a controller or Agent identity's keys and trust material.
_Avoid_: Vault, Credential Store (when implying an external service)

**Recovery Materials**:
The protected state, configuration and access materials needed to restore management without a running Manager. Materials can remain with different custodians and need not form one archive.
_Avoid_: Historical Data Backup (when referring to management recovery)

**Shared Analytics Layer**:
The Data Hub's common persisted analytical datasets intended for reuse across supported engines, distinct from engine-specific serving copies.
_Avoid_: Unified Storage (when it could imply a single physical backend or prohibit serving copies)

**Serving Copy**:
An engine-specific persisted derivative maintained for a declared analytical workload, with a distinct lifecycle from the shared dataset or source events from which it is produced.
_Avoid_: Shared Dataset (when referring to a separately maintained serving copy)

**Data Migration**:
The controlled transfer of selected data and required metadata from a source into a Customer Deployment, under an explicit preservation boundary and cutover of accepted use. It does not itself adopt the source service into lifecycle management or require table-format conversion.
_Avoid_: Service Adoption, Replication (when implying that synchronization alone completes a migration)

**Hive Migration Compatibility**:
The Data Hub's bounded commitment to preserve selected existing Hive tables and workload behavior during migration, without mandatory table-format conversion.
_Avoid_: CDP Equivalence (when implying compatibility with every CDP component, version, or extension)

**Certified Path**:
A specific platform capability or lifecycle path whose declared component combination, operations, prerequisites, and boundaries have passed the required verification. Its certification does not extend to arbitrary uses or combinations of the same components.
_Avoid_: Certified Component (when implying certification of every integration involving that component)

**Supported Dependency**:
A prerequisite included in the support boundary of a selected platform capability, without thereby becoming an independently offered platform capability.
_Avoid_: Unmanaged Prerequisite (when referring to a dependency the platform has undertaken to support)

**Source Compatibility Profile**:
A bounded class of source services, table characteristics, and workload behaviors eligible for a declared migration path under common compatibility conditions. It does not imply compatibility with every build in a vendor release family.
_Avoid_: Supported CDP Version (when implying that a vendor version alone defines migration compatibility)

**Policy Fallback**:
The native permission decision used on an admitted path when no applicable policy resolves the request. Fallback does not determine the behavior for an unknown identity or an unreadable policy store.
_Avoid_: Default allow, permissive mode

**Audit Boundary**:
The declared event coverage and retention boundary of a management or native data-plane audit path. It separates intended coverage from failure modes that can make evidence unavailable.
_Avoid_: Log filter, sampling

**Revocation Residual Window**:
The interval after an identity is revoked during which credentials already issued to it remain valid, because Kerberos provides no recall. It is bounded by credential lifetime, not by the revocation action.
_Avoid_: Immediate revocation

**Trusted Privileged Actor**:
A holder whose declared position grants authority the platform's own controls cannot constrain, such as OS root, the storage superuser, a platform service account, a certification-authority holder or the management-database administrator. Their actions are auditable, not preventable.
_Avoid_: Superuser (when implying one specific account), administrator

**Role Manifest**:
The versioned declaration of role families, the fixed instance vocabulary, variable-count roles, paths, package references and native actions, from which the privilege lists, the unit files, the coverage check, privilege preflight and the handoff packet are all derived. It names artifacts by reference and never pins an artifact identity.
_Avoid_: Host Contract Manifest (the separate prepared-host evidence document), Role Configuration Group

**Adapter**:
The compiled Go implementation of the operation contract for one Component Definition at one definition major: install, configure, observe, drain, change, adopt, offboard and the declaration of recovery prerequisites. It receives a typed request and a Target, and returns an Observation or a typed refusal. It never writes terminal state, never retries, never decides and keeps nothing in the management database; it is selected by definition identity and major and is rebuilt with the Manager rather than loaded.
_Avoid_: Plugin, Driver (when implying dynamic loading or a per-component contract)

**Component Definition**:
The versioned declarative document that describes one Managed Service at one definition major: its Service Roles, fixed instance vocabulary or variable-count families, packages and their source repository, directories with owner, group and mode, units with their account and dependencies, configuration templates and the typed surface they expose, probes, native actions paired with their actuators, effect classes, declared HA prerequisites and the privilege entries its roles need. It is validated against one published schema at build time and again when a Manager loads it, and a major the Manager does not implement is refused rather than read. It names artifacts by id and pins no identity; the Role Manifest is generated from it and the Distribution Manifest pins which definition at which major pairs with which adapter.
_Avoid_: Role Manifest (which is generated from definitions), Distribution Manifest (which pins identities), component configuration file

**Instance Vocabulary**:
The fixed product set of role instance identifiers, so that units and actuator units stay literal in one shared privilege list even though placement is free. A role whose instance count varies with the deployment shape is outside it and is admitted only through a declared family wildcard.
_Avoid_: host-derived instance name, per-host unit name

**Native Action**:
An administrative action that a component's own API or SQL cannot express, carried either by an actuator unit running one literal command as the role's own account or by the component's own network interface.
_Avoid_: component command repertoire, privileged helper

**Actuator Unit**:
A systemd unit that runs one native action with a literal `ExecStart` as the role's own account. The Agent may only start or stop it, passing no argument, name or path.
_Avoid_: privileged helper binary, sudo entry for a component command

**Distribution Manifest**:
The versioned declaration of one Platform Distribution release: the pinned identity, kind and version of every artifact it carries, the admitted operating-system and architecture cells, the payload root and the media revision. It is the only document that pins an artifact identity; every other document names an artifact by id and resolves it through this one.
_Avoid_: Role Manifest (which names artifacts by reference and never pins an identity), version lock file

**Planned Version**:
The version the release plan chose for an externally versioned artifact, carried beside the shipping version in the Distribution Manifest and compared exactly with it. It is a hypothesis the build and T0 lanes verify, not evidence; it moves only when a new release map supersedes the plan.
_Avoid_: expected version, desired version, verified version

**Deviation Record**:
The seven-part record in the Distribution Manifest that lets one artifact's shipping version differ from its Planned Version: the planned version, what the verification showed, the replacement, why it is compatible with the rest of the matrix, the decision, the date and the artifacts that moved with it. Without it the planned value stays.
_Avoid_: exception, override, waiver

**Plan-Only Manifest**:
A Distribution Manifest that declares itself a plan, whose artifacts are deterministic stand-ins without attestation rather than built content. The signed install path and the media verification refuse it; the plain load and parse that generators and tooling use admit it.
_Avoid_: draft manifest, unsigned manifest

**Bundle Identity**:
The content digest of a Component Bundle's payload, recorded once in the distribution manifest. A published identity is immutable: payload that does not reproduce it is different content and is refused.
_Avoid_: version string, artifact file name, install path

**Media Revision**:
The declared revision of a delivered artifact set, compared with the revision the distribution manifest pins. A media set that declares another revision is refused before its content is compared.
_Avoid_: bundle version, distribution version

**Integrity Aid**:
An SPDX inventory, a vulnerability check or a checksum set carried with a Component Bundle. It supports integrity and inventory review and never establishes legal clearance, source fulfilment or a certified path.
_Avoid_: clearance, certification, compliance evidence

**Manager Account**:
The installation account on a host: the account the Manager process runs as and executes approved installation and declared change with, over the verified SSH route. Its privilege list carries package, account, directory, payload, configuration and unit installation, and the unit control of management roles.
_Avoid_: root, installer account (when implying a second installation identity), the retired principal word ([ADR-0033](docs/adr/0033-the-two-host-accounts-are-the-manager-and-the-agent.md))

**Agent Account**:
The non-root system account the Agent process runs as on every managed host. Its privilege list carries routine unit control of data-plane and foundation roles and of the admitted actuator units, and never inherits the manager's installation authority or the unit of a management role.
_Avoid_: Agent root, per-family account, the retired principal word ([ADR-0033](docs/adr/0033-the-two-host-accounts-are-the-manager-and-the-agent.md))

**Manager's List**:
The single privilege list of the manager account, generated from the role manifest and identical on every host of a Customer Deployment, granting installation, declared change and the unit control of management roles.
_Avoid_: per-host list, installer sudoers, the retired letter names ([ADR-0033](docs/adr/0033-the-two-host-accounts-are-the-manager-and-the-agent.md))

**Agent's List**:
The single privilege list of the agent account, generated from the role manifest and identical on every host of a Customer Deployment, granting routine unit control of data-plane and foundation roles and of the admitted actuator units — the drain's stop among them, because it stops the declared role unit — and the component's own declared native readback, run as the role account its declaration names.
_Avoid_: per-host list, agent sudoers, the retired letter names ([ADR-0033](docs/adr/0033-the-two-host-accounts-are-the-manager-and-the-agent.md))

**Privilege Entry**:
One literal command and argument vector a host account may run without a password, emitted from the role manifest into that account's list, as root unless the entry is the component's own command and names the role account as its run-as target. The command the Agent executes is this entry, character for character.
_Avoid_: sudo rule, template, privileged helper

**Effect Note**:
The one-line statement of what a privilege entry does, shipped beside the list in a reviewed companion file so that approval does not require reading sudoers syntax.
_Avoid_: comment inside the sudoers file

**Intended Roles**:
The Service Role Instances an inventory host is meant to run, recorded on that host as data. They are read, not enforced: recording one neither installs anything nor decides where a role runs.
_Avoid_: placement, installed roles, host assignment

**Privilege Coverage**:
The computed property that every Service Role Instance a Customer Deployment intends to place carries the privilege entries its authority requires on the shared list that governs it. An uncovered role fails the deployment at plan time and is closed by a reviewed change to the shared list, never by a wider list.
_Avoid_: privilege preflight (which reads what a host actually grants), permission check

**Effective Privileges**:
What a host's own security policy actually grants one account at the moment it is read, obtained by listing them without running anything. A listing that cannot be read is a gap, never coverage.
_Avoid_: Privilege Coverage (which is computed from the Role Manifest), sudo rights

**Privilege Preflight**:
The read of a host's Effective Privileges for the agent account and their comparison with the entries the Role Manifest requires for that host's Intended Roles, reported before the first operation runs. A missing entry blocks only the affected role and names the exact line to add; a gap is a report, never a workaround.
_Avoid_: Privilege Coverage, Host Contract Manifest check (the separate prepared-host evidence document)

**Offline Repository**:
The signed, closed package repository a Platform Distribution ships, whose id the Role Manifest declares. Package installation uses it with every other repository disabled, and it stays separate from the customer's own operating-system repository.
_Avoid_: local mirror, OS repository, package channel

**Activation State**:
One of the six separately recorded states of one Component Bundle on one host — downloaded, verified, distributed-staged, selected-active, actually-running and validated. Each is reached by an explicit operation, and "installed" is never one of them.
_Avoid_: install status, deployment state, progress percentage

**Actually Running**:
The activation state recorded from the host's own observation of the binary a process executes, not from the package that was installed. It carries the unit, its main process and the digest of that executable.
_Avoid_: installed version, selected bundle, expected runtime

**Placed Document**:
A document a Platform Distribution places on a host — today the Role Manifest and its published schema — whose id and sha256 digest the Distribution Manifest pins. A placed document that does not reproduce its pinned digest is refused and the refusal is recorded.
_Avoid_: staged file, configuration file, host contract manifest

**Bootstrap**:
The Manager-led preparation of one inventory host over SSH as the manager account with the host key pinned to the inventory fingerprint, ending in an enrolled Agent. It is a Management Operation like any other: an approved plan, per-target intents, observations and audit, and it never mutates a target without an approved record.
_Avoid_: installation, provisioning, onboarding

**Role Preparation**:
The Manager-led preparation of the accounts, homes and declared paths of the Service Role Instances a host intends to place, over the same SSH route as Bootstrap. It creates only what is absent, reuses an existing account untouched, and reports rather than repairs what it did not create.
_Avoid_: Bootstrap (which prepares the host and enrolls the Agent), configuration rendering

**Policy Refusal**:
The refusal kind recorded when an authorization gap stopped an operation: only a denial that `sudo` itself wrote is one. It names the operation, the literal command line and the list that is missing the entry, leaves no partial effect and is never retried automatically.
_Avoid_: permission error, command failure, sudo error

**Command Failure**:
The refusal kind recorded when a command was permitted and attempted and did not succeed, including a failure whose text merely resembles a denial. It is never read as an authorization gap.
_Avoid_: policy refusal, native error (the host's own prose, which is recorded as a digest)

**Wrong Target State**:
The refusal kind recorded when a command was permitted and ran and the observed state afterwards contradicts the desired state. It is a state disagreement, not an authorization gap and not a broken command.
_Avoid_: command failure, drift (which is a later comparison, not a refusal)

**Handoff Packet**:
The single generated document a customer's review is: the per-role account, home, login and path ledger; both privilege lists as the bytes that are installed, beside what the recorded deployment says for each host; one `ExecStart` line per actuator unit with the role account it runs as; the artifact and runtime identities; and the declared boundaries and residual risks. It is generated from the Role Manifest and the recorded deployment and pins no identity of its own.
_Avoid_: handover document, security whitepaper, compliance report
