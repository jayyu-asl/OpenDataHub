# A runtime refusal is typed by what the host did, and a policy refusal is terminal

- Status: accepted
- Date: 2026-12-04

A refused operation is classified into exactly three kinds, and the kind follows what the host actually did. **Refused by policy** means the host refused the command before it ran: `sudo` itself denied it, or the Agent's admission refused the effect, so nothing was attempted. **Permitted but the command failed** means the host permitted the command and the command itself failed. **Permitted but the target state was wrong** means the command ran and the probe that proves the desired state contradicted it. The three are distinct in the stored record, in the audit detail and in the API and CLI read models, with stable codes and no prose, as ADR-0003 requires.

Only a denial that `sudo` itself wrote is a policy refusal. `sudo` exits with the same status for an authentication failure, a configuration or permission problem and a command it cannot execute, so the exit status cannot separate them; the denial lines `sudo` writes on its own standard error are the discriminator. A failure whose text merely resembles a denial — a service that answered `Permission denied`, a command that wanted another identity, a localized `sudo` message, a command `sudo` could not execute — is recorded as a command failure. An ambiguous failure is never recorded as an authorization gap, because a gap sends an operator to review a privilege list and a broken service sends them to a host.

This English-text rule is the Agent's, for its own invocations, which it runs under `LC_ALL=C`. The Manager does not read `sudo`'s text: ADR-0022 classifies a Manager-side refusal by the exit status of one read-only `sudo -n -l -- <argv>` probe over the same route, so a localized denial on a managed host is a policy refusal there. The three kinds, the record shape and everything below stay as this ADR records them.

A policy refusal that the host raised names the operation, the literal command line the Agent attempted and the list the entry belongs to, each as a structured field. The list is the account of the principal whose list the entry is in, derived from the role manifest, never chosen at run time. An effect the Agent's own admission refuses names the operation and nothing else, because nothing was attempted.

A policy refusal leaves no partial effect and is never retried automatically. The command was refused before it ran, so the target state is unchanged and the Agent runs no probe after it. The intent the refusal decides is terminal: it is not re-claimed under a new fencing value whatever its effect class, and an operator decision cannot reopen it. Closing the gap is a reviewed change to the shared list.

Nothing widens after a refusal or a timeout. The admission the Agent holds and the lists the generator emits are immutable at run time, a retry after an expired attempt lease re-uses the same entry, and no product path writes under `/etc/sudoers.d`. A contradictory result — a command failure that names a missing list, a policy refusal that names a command without its list, an observation that names a refusal field — is refused as an invalid result and decides no outcome.

Decided on [Spec ② — typed runtime refusal: no partial effect, no automatic retry](https://github.com/jayyu-asl/OpenDataHub/issues/111), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Classify by what the host did, with `sudo`'s own denial lines as the only evidence of a policy refusal.** Chosen: the three kinds then mean what an operator needs them to mean, and a resemblance to a denial can never manufacture an authorization gap.
2. **Classify by matching phrases anywhere in the failure text.** Rejected: `permission denied`, `must be root` and `interactive authentication required` are written by services and by `systemctl` as well as by `sudo`, so a command that ran and failed would be recorded as a privilege gap and the operator would review a list that is already correct.
3. **Classify by the exit status of `sudo`.** Rejected: `sudo` reports one status for an authentication failure, a configuration problem and a command it cannot execute, so the status cannot tell a refusal from a failure.
4. **Retry a policy refusal automatically until the entry appears.** Rejected: the entry is missing from a reviewed list, so a retry loop changes nothing on the host and hides the gap behind repeated attempts; the refusal is terminal and the gap is closed by a reviewed change to the shared list.
5. **Let the Agent append the missing entry to the list when it refuses.** Rejected: the list is one reviewed artifact for the whole deployment, as ADR-0006 records, and a host that can widen its own privilege has no bounded authority at all.

## Consequences

- **An authorization gap is never confused with a broken service.** The kind follows the host's own denial, and anything ambiguous stays a command failure, so the record an operator reads is the record the host produced.
- **A policy refusal is actionable without reconstructing an argv.** It names the operation, the literal command line and the list, end to end, in the operation record, the audit chain, the API and the CLI.
- **A policy refusal proves nothing ran.** The Agent attempts the entry once, runs no probe after a denial, and records a terminal intent, so there is no partial effect to reconcile and no automatic retry to wait out.
- **The list stays the reviewed artifact.** No runtime path appends to a list or writes under `/etc/sudoers.d`; a timeout retry re-uses the same entry, so an attempt that expires cannot become a wider attempt.
- **The record refuses to hold a contradiction.** A result whose fields disagree with its kind is an invalid result, so the three kinds stay distinct in the stored record rather than only in the code that writes it.
