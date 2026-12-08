# T0 implementation self-check — CORE-9P

case: CORE-9P
tier: T0
substrate: containers on a developer workstation or CI with one management database process per engine and the Manager's own in-process fixture over the shipped definition directory; container behaviour is not the admitted operating system's behaviour
fault_class: none
engines: postgres, mysql
what_it_proves: The definition contract slice only. In the Manager's T0 fixture on both management engines the shipped definition directory loads at major 1 with its Service Role, typed surface, effective probe, HA prerequisites and native action declared, a document with a malformed field is refused whole while naming the definition and the field, and a document at an unimplemented major is refused before any field is parsed while naming the required and the present major.
what_it_does_not_prove: Container behaviour is not the admitted operating system's behaviour, and no component behaviour is exercised: no package is installed, no directory is created, no unit exists, no ZooKeeper process runs, no quorum is formed, no probe is executed and no actuator runs as the role account. The cross-field product rules, the rendered configuration, the drift comparison and the native action are proved only by a run that carries them, and container output never enters the evidence ledger.
not_a_ledger_row: true
recorded_at: 2026-12-08T10:46:43Z
commit: 71924bb387dee1a30d8e8ad71f900b41cb387fa6
run: go test -count=1 -run TestT0SelfChecks/CORE-9P ./tests/t0

## Observed

- postgres: the manager fixture took the controller epoch and the shipped directory loaded zookeeper at major 1 with its surface, effective probe, HA prerequisites and native action declared
- postgres: a document whose account carried no creation value was refused with code schema naming the definition zookeeper and the field roles[0].account.creation, and nothing was partially loaded
- postgres: a document carrying schema_version 2 was refused before any field was parsed, naming the required major 1 and the present major 2
- postgres: the refused directory returned no definition at all, so the manager refuses start-up instead of serving a partial set
- mysql: the manager fixture took the controller epoch and the shipped directory loaded zookeeper at major 1 with its surface, effective probe, HA prerequisites and native action declared
- mysql: a document whose account carried no creation value was refused with code schema naming the definition zookeeper and the field roles[0].account.creation, and nothing was partially loaded
- mysql: a document carrying schema_version 2 was refused before any field was parsed, naming the required major 1 and the present major 2
- mysql: the refused directory returned no definition at all, so the manager refuses start-up instead of serving a partial set
