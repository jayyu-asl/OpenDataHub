# T0 implementation self-check — PRIV-B on the EL8 floor

case: PRIV-B
tier: T0
substrate: the EL8 floor (rockylinux:8), containers on a developer workstation or CI, one management database process per engine and one container with real sudo and visudo carrying the emitted lists, built from the floor's base layer with its systemctl binary removed so that the admitted control fails on the absent binary, driven by the real agent channel; container sudo behaviour is not the admitted operating system's behaviour
fault_class: none
engines: postgres, mysql
what_it_proves: Executed as the agent account in a container with real sudo, the Agent dispatches exactly the emitted agent's list entry, the host's sudo refuses a management-plane action, an undeclared account, a unit outside the declared vocabulary, a caller-chosen argument, an unapproved native action, a caller-chosen owner or mount and an unapproved bundle with no state written, an undeclared role never leaves the plan, and a removed entry produces a typed policy refusal that names the operation, the literal command and the missing list and is never retried.
what_it_does_not_prove: That an admitted unit action succeeds on the admitted operating system: the container has no systemd as init and its image removes the systemctl binary the dispatched control names, so no unit start, stop or restart is proved here; the container's sudo build, defaults and listpw behaviour are not those of an admitted EL8 or EL9 host, and no accepted-estate privilege case is claimed.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:17:02Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/PRIV-B ./tests/t0

## Observed

- postgres: the Agent dispatched the emitted entry /usr/bin/systemctl start odh-datanode-dn7.service as odh-agent over the real agent channel; the container's sudo admitted it and the control failed only because the image carries no /usr/bin/systemctl binary
- postgres: as odh-agent a management-plane action, an undeclared account, a unit outside the declared vocabulary, a caller-chosen argument, an unapproved native action, a caller-chosen owner, a caller-chosen mount and an unapproved bundle were all refused by sudo, and no role path or configuration file appeared
- postgres: an undeclared role was refused at plan time with unit_not_declared, and an effect carrying an argument was refused by the Agent's own admission before anything reached the host
- postgres: removing the line for /usr/bin/systemctl start odh-namenode-nn1.service from the installed agent's list produced a policy refusal that named the operation, the literal command and the list odh-agent, was never retried, and left the installed list unchanged
- mysql: the Agent dispatched the emitted entry /usr/bin/systemctl start odh-datanode-dn7.service as odh-agent over the real agent channel; the container's sudo admitted it and the control failed only because the image carries no /usr/bin/systemctl binary
- mysql: as odh-agent a management-plane action, an undeclared account, a unit outside the declared vocabulary, a caller-chosen argument, an unapproved native action, a caller-chosen owner, a caller-chosen mount and an unapproved bundle were all refused by sudo, and no role path or configuration file appeared
- mysql: an undeclared role was refused at plan time with unit_not_declared, and an effect carrying an argument was refused by the Agent's own admission before anything reached the host
- mysql: removing the line for /usr/bin/systemctl start odh-namenode-nn1.service from the installed agent's list produced a policy refusal that named the operation, the literal command and the list odh-agent, was never retried, and left the installed list unchanged
