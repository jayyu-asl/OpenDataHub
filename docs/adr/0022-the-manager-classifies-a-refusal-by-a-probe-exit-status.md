# The Manager classifies a policy refusal by the exit status of one `sudo` probe, and reads no `sudo` text

- Status: accepted
- Date: 2026-12-05

ADR-0012 classifies a policy refusal only when `sudo` itself wrote the denial, and it reads that denial's English text. The Agent sets `LC_ALL=C` for its own invocations, so its classification is locale-independent whatever the host's environment. The Manager cannot do that: it executes a reviewed entry over the verified SSH route, and setting the remote environment would change the executed command line, which must stay the reviewed entry character for character. `sudo`'s messages are translated — a denial on a managed host whose locale is not English is written in that locale — so the text rule recorded a localized denial as a command failure and sent an operator to look at a broken service instead of at a privilege list.

When a privileged command the Manager ran over its SSH route exits non-zero, the Manager now runs exactly one read-only follow-up over the same route: `sudo -n -l -- <argv>`, where `<argv>` is the command and arguments of the entry it just attempted, and `--` ends `sudo`'s own option parsing so the argv is checked as the entry wrote it. Exit `0` means `sudo` answers that the entry is permitted, so the outcome is a command failure. Exit `1` means `sudo` does not answer that the entry is permitted, so the outcome is a policy refusal, carrying the operation, the literal command line and the missing list in ADR-0012's shape. Any other status, and a probe the route could not run at all, stays a command failure.

No `sudo` text is read on the Manager side. The probe's status is the only evidence, so the host's locale cannot reach the classification, and the denial text a translated `sudo` writes changes nothing. The executed command line is unchanged: the Manager issues the same `sudo -n <entry argv>` it issued before this decision, and the probe is an additional query after the fact, never an alternative form of the executed command. `sudo -l` reads the policy and writes no host state, requests no password under `-n` and needs no terminal, so it widens nothing and leaves no partial effect; ADR-0005's route and ADR-0006's reviewed entry both stand. The Agent keeps its own classification, which reads the text of its own invocations under `LC_ALL=C`, and `sudoers.Refused` stays as the Agent's classifier.

The two pieces are one shared helper each: the attempted entry builds its probe argv (`sudo -n -l -- <entry argv>`), and one mapping turns a route result and its error into permitted, denied or unknown. Every Manager-side runner — bootstrap, role preparation and delivery — calls those two; none of them reads `sudo`'s standard error text any more.

Observation of the real `sudo`, in a `rockylinux:9` container with `--network host` and the packaged `sudo-1.9.17p2-4.el9_9.3`, as an account whose list carries `NOPASSWD: /usr/bin/id, /usr/bin/cat /etc/hostname`:

| Probe | Status under `LC_ALL=C` | Status under `LC_ALL=de_DE.UTF-8` |
| --- | --- | --- |
| `sudo -n -l -- /usr/bin/id` | 0 | 0 |
| `sudo -n -l -- /usr/bin/cat /etc/hostname` | 0 | 0 |
| `sudo -n -l -- /usr/bin/echo hi` | 1 | 1 |
| `sudo -n -l -- /usr/bin/mv /tmp/a /tmp/b` | 1 | 1 |

The permitted probes write the matched command to standard output and the denied probes write nothing to either stream, so the Manager has no text to read even by accident. The executed form differs under a non-English locale in exactly the way that made the text rule fail: `LC_ALL=de_DE.UTF-8 sudo -n /usr/bin/echo hi` writes `sudo: Ein Passwort ist notwendig` and exits 1, while the same command under `LC_ALL=C` writes `sudo: a password is required` and exits 1. The exit status is the same; only the English matcher disagrees.

Decided on [Spec ② — locale-independent refusal classification on the Manager side](https://github.com/jayyu-asl/OpenDataHub/issues/124), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76). This amends ADR-0012's consequence that a localized `sudo` denial is a command failure; ADR-0012's three refusal kinds, its record shape and its Agent-side text rule are unchanged.

## Considered options

1. **One read-only probe whose exit status is the only evidence, run over the same route after a non-zero exit.** Chosen: the classification stops depending on language, the executed command line stays the reviewed entry, and a query that cannot answer falls back to a command failure rather than to an authorization gap.
2. **Set `LC_ALL=C` in the remote command line.** Rejected: `sudo -n LC_ALL=C ...` is not the reviewed entry, so the command line the Manager executes would no longer be the line the list was reviewed against, and the entry could not be matched in the list at all.
3. **Keep classifying the executed command's English text.** Rejected: `sudo` ships translated messages, and the locale is the managed host's property; a German or French denial is a policy refusal that the Manager would record as a broken service.
4. **Classify by the executed command's exit status alone.** Rejected for the reason ADR-0012 records: `sudo` reports one status for an authentication failure, a configuration problem and a command it cannot execute, so the status of the attempt cannot separate a refusal from a failure. The probe asks a second, narrower question instead of reinterpreting the first answer.
5. **Probe with `sudo -l` and no `--`.** Rejected: without the terminator, the probe's meaning rests on `sudo`'s option grammar rather than on the argv the entry spells, so an entry whose own argument is one of `sudo`'s options would be read differently by a future `sudo`; the reviewed shape ends the options explicitly.

## Consequences

- **A localized denial on a managed host is a policy refusal.** The classification is the same under every locale, and the record an operator reads names the operation, the literal command line and the list.
- **A failure costs one extra read-only command.** The probe runs only when the executed entry exited non-zero, never more than once, and never for an entry the shared list does not admit, because that refusal is decided before anything runs.
- **The conservative direction is the ambiguity.** A probe that exits with any status other than `0` or `1`, and a probe the route could not start, is a command failure, so an unanswered question never manufactures an authorization gap.
- **Exit 1 is read as "not permitted", which is wider than "denied".** `sudo` also exits 1 for an entry it cannot resolve, such as a command that is not installed; that case is recorded as a policy refusal and is visible as one rather than hidden as a service failure.
- **The Agent is untouched.** Its own classification still reads the text of its own `-n` invocations under `LC_ALL=C`, where the locale is under its control, and `sudoers.Refused` stays the Agent's classifier rather than the Manager's.
- **Nothing widens.** The probe reads the policy, writes no state and appends to no list; the reviewed entry, the executed command line and the emitted lists are what they were.
