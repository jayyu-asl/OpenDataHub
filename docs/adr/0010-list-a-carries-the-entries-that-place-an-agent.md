# List A carries the literal entries that place an Agent, and principal A's own account is a customer-prepared precondition

- Status: partially superseded (ADR-0018, ADR-0021)
- Date: 2026-12-04
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

The declared starter set could not reach an enrolled Agent. It had no account entries for the two privileged principals, no directory entries for the paths the Manager and Agent management roles declare, no way to place the Agent's per-host configuration or its enrollment token, no placement for the role manifest the Agent now requires at start-up, and no entry to start an enrollment unit. Closing that gap is a reviewed change to the one shared List A, expressed through the role manifest so that the generator, the coverage check, privilege preflight and the handoff packet all read the same declaration, and reviewed as the golden diff of the emitted file.

Twelve entries are added, every one literal, identical on every host, running as `(root)`, with one effect note each:

- `/usr/sbin/groupadd --system odh-agent` and `/usr/sbin/useradd --system --no-create-home --gid odh-agent --home-dir /var/lib/odh-agent --shell /sbin/nologin odh-agent`, because principal B is the account the Agent runs as and it is created only when it is absent.
- `install -d` with a literal mode and owner for `/etc/odh` (0755, owned by `odh-manager`, so the Agent account can traverse to its own files), `/var/lib/odh/manager` (0750, `odh-manager`), `/var/lib/odh/agent` (0750, `odh-agent`) and the staging directory `/var/lib/odh-manager/bootstrap` (0700, `odh-manager`) inside principal A's own home, because the declared paths of the management roles and A's staging area do not exist on a fresh host.
- Five literal `install -m <mode> -o <owner> -g <group> <literal source> <literal destination>` placements — the per-host Agent configuration (0640), the Manager trust anchor (0644), the role manifest (0644), the published role-manifest schema (0644) and the single-use enrollment token (0400, owned by `odh-agent`) — because principal A stages each of them in its own home and root places them where the Agent account can read them.
- `/usr/bin/systemctl start odh-agent-enroll.service`, because the enrollment unit's own `User=odh-agent` carries the identity and the entry names one unit with no argument.

Nothing else is added. The Agent binary and the enrollment unit come from the signed offline repository through the existing W3 `dnf … install *` entry, so no package entry and no bundle-install wildcard is added for an application artifact, and `systemctl start odh-agent.service` is already on List A from the management singleton.

Principal A's own account is not created by this route. Bootstrap authenticates as principal A, so on a host where A is absent the route refuses with a named reason instead of attempting an account entry: A's account, its SSH public key and the two `/etc/sudoers.d` files are customer-prepared preconditions from the host-contract checklist, and the product never edits `sudoers`. Satisfying "create `odh-manager` only when absent" belongs to the `odh-manager` package or to an operator step, not to the verified SSH route.

The enrollment token never appears on a command line. Principal A writes the issued token into its own staging directory over the SSH route with the value on standard input, the literal placement entry moves it to `/var/lib/odh/agent/enrollment-token` readable only by the Agent account, and the enrollment unit runs `odh-agent enroll --config /etc/odh/agent.yaml --token-file /var/lib/odh/agent/enrollment-token`. The enrolling process deletes the token file once the attempt is made, so a retry always needs a freshly issued token; expiry reissues a new token row and no token row is ever updated.

Nothing here is executed evidence. This records which entries the shared list carries and why; every statement about behaviour stays a plan until a ledger row carries an executed run.

## Superseded

ADR-0018 replaced the destinations this decision lists with the native, fully literal layout: the Agent's configuration and trust documents live under `/etc/odh-agent/conf` and `/etc/odh-agent/ca`, the roles' `config` and `log` directories are one literal entry per rendered path, and `/etc/odh`, `/var/lib/odh/manager` and `/var/lib/odh/agent` are no longer created. ADR-0021 amends the consequence on principal A's own account: the `odh-manager` package's sysusers declaration creates it only when absent. The decision this ADR records stands: List A carries the literal entries that place an Agent, expressed through the role manifest and reviewed as the golden diff of the emitted file.

Decided on [Spec ② — Manager-led bootstrap over the verified SSH route as an approved operation](https://github.com/jayyu-asl/OpenDataHub/issues/112), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Twelve literal entries on the one shared List A, declared through the role manifest.** Chosen: the reviewed artifact is the `sudoers` file itself, the golden diff shows exactly what was widened, and every consumer of the manifest sees the same declaration.
2. **Account entries for principal A as well.** Rejected: the route authenticates as A, so it cannot create A; an entry that can never be reached by this route would widen the reviewed list with authority nothing in the product uses.
3. **A staging entry that lets A choose its own source and destination.** Rejected: a caller-chosen source or destination root is a forbidden wildcard position; the source is a literal path in A's own home and the destination is a literal path under a declared directory.
4. **Passing the enrollment token as a command argument.** Rejected: a command line is recorded, logged and visible in the process table, and a token that appears there is no longer a single-use secret.
5. **A dedicated bundle-install wildcard for the Agent application artifact.** Rejected: the Agent binary and its units come from the signed offline repository through the existing W3 entry, and a second install wildcard for an application artifact would widen the package closure for no reason.

## Consequences

- **The Agent trusts the role manifest as principal A placed it.** A swapped manifest can only make the Agent attempt commands the host's own List B refuses; digest-verifying the on-host manifest belongs to the bundle verification of the signed offline repository, not to this list.
- **A host missing one of the twelve entries stops before the first change.** The effective privileges read by `sudo -n -l` are compared with the entries the bootstrap plan requires, and the gap is reported as the exact missing lines.
- **Principal A's account is outside the product's authority on a target host.** Its absence is a named refusal, and the account layer that owns account creation, homes and role paths is a separate change.
- **Every token attempt consumes the placed file.** A retry, a refusal and a success all end with a deleted token file and therefore with a new single-use token bound to the inventory host name and SSH host fingerprint.
- **The shared list stays one list.** No per-host file, no helper binary and no runtime widening; a future gap is closed by another reviewed change to this file and its golden diff.
