# The Agent is the executor: admission is the list, and run-as is the entry's property

- Status: accepted
- Date: 2026-12-10

Until now the Manager did its work from its own account. Every adapter received a `Target` that the Manager bound, dialled as the manager account and ran whatever the adapter decided to run, gated by the manager's own sudoers list. The process that runs on the host, survives the Manager and knows the host — the Agent — could only be asked to start, stop or restart a unit. Every other host action therefore crossed a connection that exists for onboarding, and an action the manager's list did not carry could not run in production at all.

The Agent is the executor. An adapter still issues literal argv and learns nothing about which process runs it: the target binding decides. In production the Manager renders, plans, records and audits; the Agent runs.

Three properties follow, and each is a rule rather than an arrangement.

**Admission is the list.** The Agent runs a command only when the agent list carries an entry that admits it, with the wildcard rules the list already has. The match is on the literal command line — the argv joined by single spaces, exactly the text the entry was derived to — so the reviewed diff of the emitted list is the statement of what the Agent may run, with one residual: a component command is admitted by its declared shape rather than by the exact emitted text, because the placed role manifest does not carry the resolved bundle directory the emitted line pins, so admission is a narrow superset of the list that `sudo` closes at the last inch ([#170](https://github.com/jayyu-asl/OpenDataHub/issues/170)). An argv element that carries `*`, `?` or `[` is never matched against an entry: a wildcard is a property of the reviewed entry, not of the request. A command with no entry and no read-only allowlist match is refused before anything runs, with the `policy_refused` code, the command text and the list's account; nothing retries it automatically.

**Run-as is the entry's property.** An entry names the account its command runs as, and the emitted line renders `<account> ALL=(<run-as>) NOPASSWD: <argv>`, `(root)` when it names none. The Agent runs a granted command as `sudo -n -u <run-as> <argv>`, so the bounds on a role-owned command are the role account's own permissions rather than root's. The manager's route keeps the same reading of an admitted line, and a read-only command that needs no privilege runs as the Agent's own non-root account with no sudo. That allowlist is the host contract's rule 6 made executable — a `check`-style probe needs no entry — and it carries the whole shipped set: `cat`, `getent`, `nc`, `stat -c`, `test -x`, `rpm --query`, `find` in a form that only reads, `systemctl show`, `sha256sum`, and the ZooKeeper client's read verbs. One allowlist package answers that question for the Agent, which is the process that runs commands unprivileged.

**The Manager records what the Agent answered.** The run-command effect carries an argv and optional standard input. Its result carries the exit status, the standard output and the standard error, and the observation the Manager writes carries the same, with the evidence digest computed from exactly those stored bytes so a verifier can recompute it from the record. A non-zero exit status is not an error: it is the effect's own answer, and the adapter decides what it means, as the adapter contract requires. The Agent bounds each stream at 8 KiB and marks the truncation it performed, so a large output cannot silently lose the fact that it was cut.

A command is its own operation. It is one step, one target and one intent of kind `agent_command`, submitted through the same operation service as everything else — approved intent being the submitter approving their own plan — and claimed by the Agent through the existing claim, acknowledgement and result exchange, with the argv and stdin stored on the intent so the claim rebuilds exactly what was planned. The operation service's two dispatch gates — the declared-target check and the privilege preflight — ask the derivation for a unit, and a command is not a unit, so those two gates are bypassed for this kind and only this kind. The gate that matters is admission, and it is on the host. The Manager awaits the command's terminal state and returns the adapter's result, or the Agent's typed policy refusal, or a typed failure; a command that never answers is cancelled rather than guessed at.

The consequence for the rest of the release is that a component operation and the commands inside it no longer share one record: the drain remains one operation with one attempt and one audit row, and the commands it issues are separate command operations with one attempt each. That is deliberate — a step per command would make the drain's history read as many actions, and the drain's own record would lose the fact that it issued one withdrawal.

Decided on [Spec ③ follow-ups — The Agent runs the command the list admits, and returns its output](https://github.com/jayyu-asl/OpenDataHub/issues/158) under [The Agent executes every host action](https://github.com/jayyu-asl/OpenDataHub/issues/153) and the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Let the Agent run an argv after a manager-side decision alone.** Rejected: a compromised Manager could then ask for any command, and the reviewed list would stop being the statement of what a host permits.
2. **Keep the Manager as executor and widen the manager's list with the drain stop.** Rejected: it gives the manager account routine role control, and it keeps the boundary that made the action cross the onboarding connection in the first place.
3. **Carry run-as as a wrapper the executor parses (`runuser -u … -- …`).** Rejected: the manager's route then has to understand one component's wrapper, which is exactly how the native action's readback stopped being expressible. Run-as is data on the entry.
4. **Make every command a step of the operation that issues it.** Rejected: the drain would record many steps and many attempts for one action, and the one-attempt invariant the ordering record depends on would be gone.
5. **Let a retry re-run an unanswered command.** Rejected: a command is not known to be safe to retransmit, so it is `non_retryable`; an unanswered command is cancelled and reported rather than run twice.

## Consequences

- The Agent's effect vocabulary grows one kind, `EFFECT_KIND_RUN_COMMAND`, with `argv` and `stdin` on the effect and `exit_status`, `stdout`, `stderr` and the two truncation marks on the result. The generated protobuf files are regenerated and committed with the contract.
- The Manager's observation record and its `target_intent` gain new columns in new migration versions on both engines; no applied migration is rewritten.
- The probe vocabulary gains `command_completed` with the desired state `completed`, and `run_command` names the kind.
- A new stable code, `command_unanswered`, and the existing `policy_refused` and `command_failed`, are what a caller of a command operation keys on; `command_malformed` refuses a command the Manager cannot dispatch.
- Admission and run-as read the same emitted lists on the Agent's command path and on the manager's host-preparation route, so the two cannot disagree about what an entry grants. The read-only allowlist is the Agent's.
- The drain stop and the native readback become list entries with their own run-as accounts, and the adapter stops naming an account. That is where the two actions that motivated this decision actually start running in production.
- A command that a list no longer carries is refused by the Agent at claim time, not by the Manager at submission: the Manager cannot know which host holds which list, and the host is the authority that can.
