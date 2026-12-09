# The Agent's executed command line is the reviewed privilege entry, emitted and run from one function

- Status: accepted
- Date: 2026-12-04
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

Every admitted effect the Agent performs is invoked as `sudo -n` followed by exactly the literal command line that the shared privilege list grants, character for character: the executable path, the verb and the unit as the entry states them. There is no shell, no wrapper, no interpreter and no argument the Agent chose. `-n` keeps the invocation non-interactive, so a host that lacks the entry answers with a refusal instead of a password prompt.

The entry text and the executed command are derived from one function. That function is a pure function of the role manifest — families, the fixed instance vocabulary, paths, packages and native actions — and it yields the command and argument vector; the generator writes that value into the shared `sudoers` file for the principal and into its effect-note companion, and the executor builds the argv it runs from the same value. The file a customer's security reviewer reads and the command that runs on the host are therefore one artifact rather than two that agree by convention, and a diff of the shipped file against a golden artifact is a test of what executes. A privilege widening cannot reach one without reaching the other.

The Agent never edits `sudoers` and never widens a list at runtime. On a host that lacks the entry, the result is a policy refusal that names the operation, the literal command and the missing list, leaves no partial effect, is never retried automatically, and stays in the operation record; the gap is closed by a reviewed change to the shared list. Records carry stable codes and identifiers rather than prose, as ADR-0003 requires.

Nothing here is executed evidence. This records how the executed command line is derived; every statement about behaviour stays a plan until a ledger row carries an executed run.

Decided on [Spec ② decision — Manager-side installation over the verified SSH route, and the Agent executing the reviewed privilege entry](https://github.com/jayyu-asl/OpenDataHub/issues/105), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **The Agent runs `sudo -n` with the literal entry from the shared list, and the emitted entry text and the executed argv come from one function.** Chosen: the reviewed artifact is the executed artifact, so a security review of the file is a review of what the Agent can do, and the two cannot drift because there is only one value.
2. **The Agent assembles its own command line, and the list is written to match it.** Rejected: the file the reviewer approves and the command that runs would become two artifacts kept in step only by discipline, and the golden diff that guards the file would say nothing about what executes.
3. **A privileged helper binary named on a list.** Rejected: a single opaque helper moves the review inside a binary the customer cannot inspect. The entry has to be the real command and argument vector, readable in the file, with no `ALL`, no `sh -c`, no `env`, no interpreter and no `find -exec`.
4. **Per-host list files.** Rejected: one List A and one List B for the whole deployment are reviewed once and are the same on every host, because the lists describe what a principal may do to a role family and never where the role runs. A per-host file would encode placement in privilege, make every added host a new review, and replace the shared-list decision with variants nobody has read together.
5. **An Agent that installs.** Rejected: installation authority belongs to principal A's list and is executed by the Manager over the verified SSH route, as ADR-0005 records. An installing Agent would put package, account, directory, payload and unit authority on the non-root Agent's list, which covers approved routine operations and never inherits A's installation authority.

## Consequences

- **The reviewed file is the executed file.** A customer's security reviewer approves the command lines that actually run, with no translation step between the artifact and the host.
- **One function, one golden diff.** A change that widens a privilege reaches the shipped file and the executed argv together, so the CI diff against the golden artifact fails the build instead of leaving a silent gap.
- **The Agent's admitted effects stay narrow.** It controls unit state and starts or stops the admitted role actuator units, whose `ExecStart` is literal and shipped with the Component Bundle; it holds no write path to `sudoers`, no component binary, no interpreter and no component principal.
- **A missing entry is a typed refusal, not a retry loop.** The refusal names the operation, the literal command and the missing list, leaves no partial effect and is never retried automatically; closing the gap is a reviewed change to the shared list.
- **The Agent's own record of what it ran is the entry text.** The literal command in a refusal record is the same value the generator emitted, so a refusal can be compared with the shipped list without reconstructing an argv from a log line.
