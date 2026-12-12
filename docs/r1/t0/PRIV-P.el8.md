# T0 implementation self-check — PRIV-P on the EL8 floor

case: PRIV-P
tier: T0
substrate: the EL8 floor (rockylinux:8), containers on a developer workstation or CI, one management database process per engine and one container with real sudo for the privilege read; container sudo behaviour is not the admitted operating system's behaviour
fault_class: none
engines: postgres, mysql
what_it_proves: Reading effective privileges runs sudo -n -l and nothing else, the report names every missing line with the exact entry to add and the list it belongs to, and a missing entry refuses only the affected role while the other role instance on the same host is claimed and completed.
what_it_does_not_prove: The admitted operating system's sudo policy: the container's sudo build, its defaults and its listpw behaviour are not those of an admitted EL8 or EL9 host, and no accepted-estate privilege case is claimed here.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:17:19Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/PRIV-P ./tests/t0

## Observed

- postgres: in a container with real sudo the Agent ran /usr/bin/sudo -n -l and nothing else, and the report covered both intended role instances
- postgres: removing the line for /usr/bin/systemctl restart odh-namenode-nn1.service from the installed list reported that exact line, the list odh-agent and the reason no_list_entry
- postgres: the missing entry refused only the namenode intent, while the datanode intent was claimed over the agent channel and completed
- postgres: the report was recorded once per read in the management audit chain and read back through the authenticated API
- mysql: in a container with real sudo the Agent ran /usr/bin/sudo -n -l and nothing else, and the report covered both intended role instances
- mysql: removing the line for /usr/bin/systemctl restart odh-namenode-nn1.service from the installed list reported that exact line, the list odh-agent and the reason no_list_entry
- mysql: the missing entry refused only the namenode intent, while the datanode intent was claimed over the agent channel and completed
- mysql: the report was recorded once per read in the management audit chain and read back through the authenticated API
