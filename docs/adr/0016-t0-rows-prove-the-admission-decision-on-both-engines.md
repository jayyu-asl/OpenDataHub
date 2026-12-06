# A T0 self-check row proves the admission decision on both engines against a container substrate, and records what the container cannot carry as not proved

- Status: accepted
- Date: 2026-12-04

A T0 row runs the real Manager stack over both database engines **and** against a container that carries real `sudo` and `visudo`, so the row's `engines: postgres, mysql` is literally true of what ran. The container is the substrate for the host side of the case; it is never the admitted operating system, and no row records container `sudo` behaviour, container users, a container mount table or a container package manager as the behaviour of an admitted EL8 or EL9 host.

The route that carries the Manager's commands into the container is a stand-in for the verified SSH route. It addresses the host as the principal the Manager would address, with the inventory fingerprint it would pin, and it records every command line it carried, so a row can assert what ran, as which identity, with what exit and what observation. It proves nothing about the SSH transport, and a row that uses it says so.

A container without systemd as init cannot prove that an admitted unit action succeeds on the admitted operating system. A row that dispatches such an action records the admission decision — the host's `sudo` admitted the entry and the control failed only on the absent binary — and states that no unit start, stop or restart is proved. No row creates the binary a reviewed list names in order to manufacture a success; a faked `/usr/bin/systemctl` would turn an absent substrate into evidence.

A T0 row never becomes an acceptance row. Every record carries the not-a-ledger-row marker, the acceptance files never refer to a T0 record, and a case without a run on the estate stays unexecuted.

Decided on [Spec ② — T0 self-check rows for PRIV-A, PRIV-B, ACCT and DELIV-OFF](https://github.com/jayyu-asl/OpenDataHub/issues/117), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Run every row on both engines against the real Manager stack, plus a container substrate for the host side.** Chosen: the record's engine claim stays literally true, the Manager-side record, audit and read model are the real ones, and the container is used only for what a container can honestly carry.
2. **Generalise the record validator so a container-only row may name no engine.** Rejected: the assertion `engines: postgres, mysql` would stop being literally true, and the four existing rows would lose the check that they really ran on both engines; a row that cannot run on both engines is a row whose substrate is not yet sufficient.
3. **Install systemd in the container and start the units the list names.** Rejected: a container without systemd as init cannot prove an admitted unit action on the admitted operating system, and a binary written to stand in for `/usr/bin/systemctl` would manufacture a success the host never produced.
4. **Carry the Manager's commands over a real SSH server inside the container.** Rejected for R1 T0: it adds an `sshd`, a host key and a key ceremony to a self-check whose claim is the privilege decision and not the transport, and it would tempt a row to record transport behaviour as host behaviour; the route is a declared stand-in instead.
5. **Record the container's own refusals as evidence about the admitted operating system.** Rejected: the container's `sudo` build, defaults and `listpw` behaviour are not an admitted host's, so a row that recorded them would turn an implementation self-check into an acceptance claim.

## Consequences

- **Every T0 row's engine claim is checkable.** The validator keeps asserting both engines, and a row that cannot satisfy it must extend the substrate rather than the assertion.
- **The container is bounded in what it may claim.** It carries the admission decision, the typed refusal end to end, the named missing command and the absence of a partial effect; it never carries a unit action's success, an admitted host's sudo policy or an estate result.
- **A missing substrate is visible rather than waived.** The record names what it does not prove, so a row that stops at the absent systemd binary is read as an open gap and not as a pass.
- **The route is a declared stand-in.** The commands a row asserts are the commands the Manager issued, but no row claims the SSH transport, and a change to the route cannot silently widen what a row proves.
- **No T0 row can become evidence.** The marker, the untouched acceptance files and the estate tier keep a self-check out of the ledger, so a passing row is an implementation signal and never a requirement's result.
