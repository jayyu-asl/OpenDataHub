# The `odh-manager` account is created only when absent by the `odh-manager` package's sysusers declaration

- Status: accepted
- Date: 2026-12-05
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

Spec story 5 asks the platform to create `odh-manager`, `odh-agent` and each role account only when absent, so that a customer's existing accounts are reused untouched. `odh-agent` and the role accounts are covered by literal List A entries: bootstrap runs them as principal A, every one of them creates only what is missing, and `ACCT` proves an existing account is reused with no privileged command but the reads of the effective privileges. `odh-manager` was not covered and cannot be covered that way. Bootstrap authenticates as principal A, so a host where A is absent refuses with a named reason, and an entry that creates A could never be reached by a route that already runs as A. ADR-0010 recorded that as a customer-prepared precondition and left "create `odh-manager` only when absent" belonging to "the `odh-manager` package or to an operator step", undecided.

The package decides it, declaratively. The `odh-manager` package ships `/usr/lib/sysusers.d/odh-manager.conf`:

```
u odh-manager - "ODH Manager" /var/lib/odh-manager /sbin/nologin
```

`systemd-sysusers` applies the declaration when the package is installed. On a host where the account is absent the `u` line creates `odh-manager` and, with it, the group of the same name; `-` asks for a system uid instead of a prescribed number; the home field is `/var/lib/odh-manager` and the shell `/sbin/nologin`; no home directory is created. On a host where the account already exists, `systemd-sysusers` only creates, so the account and its group keep the uid, home, shell and description the customer gave them. That is the whole guarantee: one declaration, applied on every install and every upgrade, that creates when absent and never modifies.

The repository carries the declaration as `contracts/host/sysusers/odh-manager.conf` — the file the package installs unmodified — and a container test that applies it on `rockylinux:9` with the distribution's own `systemd-sysusers`. The first run on a clean image must produce the declared account and its group, with the declared description, home and shell, and no home directory. The second run, after the account was pre-created with a different uid, home and shell, must leave the account and its group exactly as they were. The test lives outside the T0 self-checks: it is a unit check of one declaration, not an `ACCT` ledger row.

Nothing is added to List A and nothing in the product writes an account or a home for principal A. The declaration is an artifact of the package, applied by the package manager on the host that runs the Manager, and it stays outside every privilege list the product emits and reviews. The boundary that remains is the one ADR-0010 drew and this ADR keeps: the product never creates A over the verified SSH route, so on every host where A connects to the Manager, A's account and its SSH public key are what the customer places.

Decided on [Spec ② — create odh-manager only when absent](https://github.com/jayyu-asl/OpenDataHub/issues/121), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **A `systemd-sysusers` declaration shipped by the `odh-manager` package.** Chosen: the declaration is the native statement of "this account, these attributes, only when absent", the package manager applies it on install and upgrade without a product process running, and the semantics the guarantee rests on are the operating system's own idempotence rather than a product-side check.
2. **A literal List A account entry for principal A.** Rejected, as in ADR-0010: the route runs as A, so it cannot create A, and an entry that can never be reached would widen the reviewed list with authority nothing in the product uses.
3. **A declared operator step that runs `useradd` once.** Rejected: the step would be prose with no artifact to run, no test that could fail, and no way to keep the declared home and shell from drifting from what a customer actually did.
4. **A guarded account creation inside a product process.** Rejected: it would need root or a privileged entry on the Manager's own host for one account, and it would replace a declarative, package-managed statement with product code that has to re-implement "only when absent" and could get it wrong.
5. **Creating principal A's account over the verified SSH route.** Rejected: bootstrap authenticates as A, so the account is the precondition of the route and never its effect.

## Consequences

- **ADR-0010's consequence on principal A's account is amended.** That ADR stated the account guarantee as out of reach and left A's own account a customer-prepared precondition. The guarantee is now met by the declaration the package ships, not by the verified SSH route, whose refusal for a host without A stands unchanged. On the host that runs the Manager, the account is created only when absent by the package; on every other host, A's account, its SSH public key and the two `/etc/sudoers.d` files remain what the customer places, and the product never edits `sudoers`.
- **The host-contract bootstrap checklist names the mechanism.** The step that creates `odh-manager` when it is absent is the package install and its `systemd-sysusers` declaration, with the home and shell it declares, and the checklist says so instead of naming an account an operator must create by hand.
- **The home is a value, not a directory.** The manager role declares no home requirement, so the declaration sets the home field and creates nothing; the manager role's own directories are placed by the List A directory entries. A customer who wants a home directory for the account creates it, exactly as for any other package account, and the platform never treats the value as a directory it owns.
- **An existing account is not a repair path.** Because the declaration only creates, a host whose `odh-manager` already exists with another home or shell keeps it, and no upgrade silently rewrites it. An operator who needs the declared values changes the account themselves.
- **The declaration is one file, not one per host.** It carries no host, cluster or deployment input, so the same declaration serves every Manager host and stays reviewable as a single line.
- **The container test pins the admitted EL9 image, not every admitted OS cell.** It executes the declaration on `rockylinux:9`, the EL9 substrate the other container checks use; an EL8 host applies the same `systemd-sysusers` mechanism, which this decision relies on but does not execute.
